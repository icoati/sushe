// admin_imports.go — 「项目维护」「用户管理」的批量导入与模板下载（2026-12-31）。
//
//   - 项目维护（仅超级管理员）：上传 CSV/XLSX，列：项目名称、公司、区域。
//     按项目名称 upsert：已存在则更新公司/区域（并同步到该项目名下全部房源），
//     不存在则新建；逐行给出失败原因，不影响其它行。
//   - 用户管理（具备「用户管理」后台权限的管理员）：上传 CSV/XLSX，列：
//     用户名、密码、显示名（选填）、手机号（选填）。复用 AdminCreateUser，
//     新账号直接可用（跳过注册审核）并自动加入默认台账；重名账号记为失败行。
package rental

import (
	"errors"
	"fmt"
	"strings"

	"smallgo/server/audit"
	"smallgo/server/database"
	"smallgo/server/response"
	"smallgo/server/user"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const adminImportMaxRows = 500

type adminImportRowError struct {
	Row    int    `json:"row"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// setupProjectImportAdminRoutes 项目维护导入（仅超级管理员，管理端路由组）。
func setupProjectImportAdminRoutes(admin *gin.RouterGroup, db *gorm.DB) {
	superOnly := user.RequireSuperAdmin(db)
	admin.GET("/rental/projects/import/template", superOnly, handleProjectImportTemplate(db))
	admin.POST("/rental/projects/import", superOnly, handleProjectImport(db))
}

// setupUserImportAdminRoutes 用户管理导入（管理端路由组已带「用户管理」权限门禁）。
func setupUserImportAdminRoutes(admin *gin.RouterGroup, db *gorm.DB) {
	admin.GET("/users/import/template", handleUserImportTemplate(db))
	admin.POST("/users/import", handleUserImport(db))
}

// readAdminImportTable 读取导入上传文件（CSV/XLSX），返回去掉表头后的数据行与原始表头。
func readAdminImportTable(c *gin.Context) (rows [][]string, header []string, errMsg string) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		return nil, nil, "请选择要导入的 CSV / XLSX 文件"
	}
	if fileHeader.Size > maxImportBytes {
		return nil, nil, "导入文件不能超过 2MB"
	}
	lowerName := strings.ToLower(fileHeader.Filename)
	if !strings.HasSuffix(lowerName, ".csv") && !strings.HasSuffix(lowerName, ".xlsx") {
		return nil, nil, "只支持 .xlsx 或 .csv 文件；Excel 里请另存为「Excel 工作簿(.xlsx)」或「CSV UTF-8」后再导入"
	}
	f, err := fileHeader.Open()
	if err != nil {
		return nil, nil, "读取上传文件失败"
	}
	defer f.Close()
	records, err := readImportRecords(f)
	if err != nil {
		return nil, nil, err.Error()
	}
	if len(records) == 0 {
		return nil, nil, "文件是空的：第一行需要是表头（请下载模板后填写）"
	}
	if len(records) > adminImportMaxRows+1 {
		return nil, nil, fmt.Sprintf("一次最多导入 %d 行，当前 %d 行；请拆分后分批导入", adminImportMaxRows, len(records)-1)
	}
	return records[1:], records[0], ""
}

// findHeaderIndex 在归一化后的表头里找第一个命中的列下标（未找到返回 -1）。
func findHeaderIndex(header []string, aliases ...string) int {
	for i, h := range header {
		n := normalizeHeaderCell(h)
		for _, a := range aliases {
			if n == normalizeHeaderCell(a) {
				return i
			}
		}
	}
	return -1
}

// cellAt 安全取某一列的值（行短于表头时返回空串）。
func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func isBlankImportRow(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// adminImportLedgerID 解析项目导入落到的台账：?ledger_id= 优先，否则单台账默认台账。
func adminImportLedgerID(db *gorm.DB, c *gin.Context) (uint, bool) {
	if raw := strings.TrimSpace(c.Query("ledger_id")); raw != "" {
		if id, err := parseUintStrict(raw); err == nil && id > 0 {
			var l Ledger
			if err := db.Select("id").Where("id = ?", id).First(&l).Error; err == nil {
				return l.ID, true
			}
		}
		response.ErrorBadRequest(c, "台账不存在")
		return 0, false
	}
	if l := defaultLedger(db); l != nil {
		return l.ID, true
	}
	response.ErrorBadRequest(c, "请指定要导入的台账")
	return 0, false
}

func parseUintStrict(raw string) (uint, error) {
	var v uint64
	if raw == "" {
		return 0, errors.New("empty")
	}
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return 0, errors.New("invalid")
		}
		v = v*10 + uint64(ch-'0')
		if v > 1<<31 {
			return 0, errors.New("overflow")
		}
	}
	return uint(v), nil
}

// handleProjectImportTemplate 下载项目导入模板（xlsx）。
func handleProjectImportTemplate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		rows := [][]string{
			{"项目名称", "公司", "区域"},
		}
		writeXLSX(c, rentalExportFilename("项目导入模板", "xlsx"), rows)
	}
}

// handleProjectImport 批量导入项目（项目名称、公司、区域）。
func handleProjectImport(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ledgerID, ok := adminImportLedgerID(db, c)
		if !ok {
			return
		}
		rows, header, errMsg := readAdminImportTable(c)
		if errMsg != "" {
			response.ErrorBadRequest(c, errMsg)
			return
		}
		nameIdx := findHeaderIndex(header, "项目名称", "项目名", "项目", "所属项目")
		branchIdx := findHeaderIndex(header, "公司", "分公司", "所属公司", "所属分公司")
		regionIdx := findHeaderIndex(header, "区域", "大区", "片区", "宿舍区域")
		if nameIdx < 0 {
			response.ErrorBadRequest(c, "表头缺少「项目名称」列，请下载模板后填写")
			return
		}
		// 确保已有房源里的项目先补进字典，导入同项目名时走更新而不是重复新建
		if err := ensureProjectsFromRooms(db, ledgerID); err != nil {
			response.ErrorInternal(c, "整理项目失败")
			return
		}

		created, updated, skipped := 0, 0, 0
		rowErrs := make([]adminImportRowError, 0)
		seen := map[string]bool{}
		for i, row := range rows {
			line := i + 2 // 表头占第 1 行
			if isBlankImportRow(row) {
				continue
			}
			name := cellAt(row, nameIdx)
			branch := cellAt(row, branchIdx)
			region := cellAt(row, regionIdx)
			fail := func(reason string) {
				rowErrs = append(rowErrs, adminImportRowError{Row: line, Name: name, Reason: reason})
			}
			if name == "" {
				fail("项目名称不能为空")
				continue
			}
			if len([]rune(name)) > 128 {
				fail("项目名称不能超过 128 个字")
				continue
			}
			if len([]rune(branch)) > 64 {
				fail("公司不能超过 64 个字")
				continue
			}
			if len([]rune(region)) > 64 {
				fail("区域不能超过 64 个字")
				continue
			}
			if seen[name] {
				fail("文件内项目名称重复")
				continue
			}
			seen[name] = true
			if !projectAllowed(db, c, ledgerID, name) {
				fail("没有该项目的数据权限")
				continue
			}

			var existing Project
			err := db.Where("org_id = ? AND name = ?", ledgerID, name).First(&existing).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				fail("查询项目失败")
				continue
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				p := Project{LedgerID: ledgerID, Name: name, Branch: branch, Region: region}
				if err := db.Create(&p).Error; err != nil {
					fail("创建项目失败")
					continue
				}
				created++
				continue
			}
			// 已有项目：只更新本次提供了值的字段（留空视为保持原值）。
			nextBranch, nextRegion := existing.Branch, existing.Region
			if branch != "" {
				nextBranch = branch
			}
			if region != "" {
				nextRegion = region
			}
			if nextBranch == existing.Branch && nextRegion == existing.Region {
				skipped++
				continue
			}
			err = db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&Project{}).Where("id = ? AND org_id = ?", existing.ID, ledgerID).
					Updates(map[string]interface{}{"branch": nextBranch, "region": nextRegion}).Error; err != nil {
					return err
				}
				// 与单条编辑同口径：公司/区域以项目维护为准，同步到名下全部房源。
				return tx.Model(&Room{}).
					Where("org_id = ? AND project = ?", ledgerID, name).
					Updates(map[string]interface{}{"branch": nextBranch, "region": nextRegion}).Error
			})
			if err != nil {
				fail("更新项目失败")
				continue
			}
			updated++
		}

		audit.Log(db, c, "rental_project_import", "project", ledgerID,
			fmt.Sprintf("批量导入项目：新增 %d，更新 %d，未变 %d，失败 %d", created, updated, skipped, len(rowErrs)))
		response.Success(c, gin.H{
			"created": created,
			"updated": updated,
			"skipped": skipped,
			"failed":  len(rowErrs),
			"errors":  rowErrs,
		})
	}
}

// handleUserImportTemplate 下载用户导入模板（xlsx）。
func handleUserImportTemplate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		rows := [][]string{
			{"用户名", "密码", "显示名", "手机号"},
		}
		writeXLSX(c, rentalExportFilename("用户导入模板", "xlsx"), rows)
	}
}

// handleUserImport 批量导入用户账号（用户名、密码、显示名、手机号）。
func handleUserImport(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		rows, header, errMsg := readAdminImportTable(c)
		if errMsg != "" {
			response.ErrorBadRequest(c, errMsg)
			return
		}
		userIdx := findHeaderIndex(header, "用户名", "账号", "登录名", "username")
		passIdx := findHeaderIndex(header, "密码", "初始密码", "password")
		displayIdx := findHeaderIndex(header, "显示名", "姓名", "昵称", "display_name")
		phoneIdx := findHeaderIndex(header, "手机号", "手机", "电话", "phone")
		if userIdx < 0 {
			response.ErrorBadRequest(c, "表头缺少「用户名」列，请下载模板后填写")
			return
		}
		if passIdx < 0 {
			response.ErrorBadRequest(c, "表头缺少「密码」列，请下载模板后填写")
			return
		}

		created := 0
		rowErrs := make([]adminImportRowError, 0)
		for i, row := range rows {
			line := i + 2
			if isBlankImportRow(row) {
				continue
			}
			username := cellAt(row, userIdx)
			password := cellAt(row, passIdx)
			displayName := cellAt(row, displayIdx)
			phone := cellAt(row, phoneIdx)
			fail := func(reason string) {
				rowErrs = append(rowErrs, adminImportRowError{Row: line, Name: username, Reason: reason})
			}
			if username == "" {
				fail("用户名不能为空")
				continue
			}
			if password == "" {
				fail("密码不能为空")
				continue
			}
			if len([]rune(displayName)) > 40 {
				fail("显示名不能超过 40 个字符")
				continue
			}
			u, err := user.AdminCreateUser(db, username, password, phone)
			if err != nil {
				switch {
				case errors.Is(err, user.ErrUserExists):
					fail("用户名已存在")
				case errors.Is(err, user.ErrPasswordTooShort), errors.Is(err, user.ErrPasswordTooLong),
					errors.Is(err, user.ErrPhoneInvalid), errors.Is(err, user.ErrUsernameRequired),
					errors.Is(err, user.ErrUsernameTooLong):
					fail(err.Error())
				default:
					fail("创建失败")
				}
				continue
			}
			if displayName != "" {
				if err := db.Model(&database.User{}).Where("id = ?", u.ID).
					Update("display_name", displayName).Error; err != nil {
					fail("显示名保存失败")
					continue
				}
			}
			created++
		}

		audit.Log(db, c, "user_import", "user", 0,
			fmt.Sprintf("批量导入用户：成功 %d，失败 %d", created, len(rowErrs)))
		response.Success(c, gin.H{
			"created": created,
			"failed":  len(rowErrs),
			"errors":  rowErrs,
		})
	}
}
