// projects.go — 项目维护（项目 → 公司 / 区域）2026-12-31。
//
// 背景：房源上的「项目名称 / 公司 / 区域」原本都是宿管手打的自由文本，
// 容易出现同项目多种写法（错字、简称），导致按项目筛选与按项目授权漏数据。
// 这里增加一份台账级项目字典：
//   - 项目名称唯一，统一维护它对应的公司与区域；
//   - 新增/编辑房源时从字典里选项目，保存时自动带出公司与区域；
//   - 修改项目名/公司/区域会同步更新该项目下的全部房源；
//   - 还有房源在用的项目不允许删除。
//
// 兼容：打开项目列表时会自动把房源里已有、但字典里还没有的项目补建进来
// （公司/区域取该项目下有值的房源），因此历史数据与导入数据无需迁移。
package rental

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"smallgo/server/audit"
	"smallgo/server/database"
	"smallgo/server/response"
	"smallgo/server/user"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Project 是台账级的项目字典：项目名称 → 公司 / 区域。
type Project struct {
	ID       uint   `gorm:"primarykey" json:"id"`
	LedgerID uint   `gorm:"column:org_id;not null;default:0;index;uniqueIndex:idx_project_ledger_name" json:"ledger_id"`
	Name     string `gorm:"size:128;not null;uniqueIndex:idx_project_ledger_name" json:"name"`
	Branch   string `gorm:"size:64" json:"branch"`
	Region   string `gorm:"size:64" json:"region"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Project) TableName() string { return "projects" }

func init() {
	database.RegisterModels(&Project{})
}

// projectView 项目列表出参：附带该项目下当前有多少间房源（删除前提示用）
// 以及绑定在该项目上的负责成员（含账号权限级别）。
type projectView struct {
	ID        uint                 `json:"id"`
	Name      string               `json:"name"`
	Branch    string               `json:"branch"`
	Region    string               `json:"region"`
	RoomCount int64                `json:"room_count"`
	Members   []projectMemberView  `json:"members"`
	UpdatedAt time.Time            `json:"updated_at"`
}

// projectMemberView 项目负责成员：权限级别按账号统一生效（manage/edit/view/none）。
type projectMemberView struct {
	UserID      uint   `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Level       string `json:"level"`
}

// 项目成员绑定级别。
const (
	ProjectLevelManage = "manage" // 管理：房源/住宿员工/统计完全权限（含删除/导入）
	ProjectLevelEdit   = "edit"   // 编辑：可新增/编辑，不能删除
	ProjectLevelView   = "view"   // 只读：只能查看
	ProjectLevelNone   = "none"   // 无任何模块权限
)

// projectLevelLabel 权限级别中文名（提示与审计用）。
func projectLevelLabel(level string) string {
	switch level {
	case ProjectLevelManage:
		return "管理"
	case ProjectLevelEdit:
		return "编辑"
	case ProjectLevelView:
		return "只读"
	}
	return "无权限"
}

// projectMemberLevel 按账号在台账里的模块权限反推项目绑定级别。
func projectMemberLevel(perms ModulePerms) string {
	rooms, tenants := perms[ModuleRooms], perms[ModuleTenants]
	if permRank[rooms] >= permRank[PermFull] && permRank[tenants] >= permRank[PermFull] {
		return ProjectLevelManage
	}
	if permRank[rooms] >= permRank[PermEdit] && permRank[tenants] >= permRank[PermEdit] {
		return ProjectLevelEdit
	}
	if permRank[rooms] >= permRank[PermView] || permRank[tenants] >= permRank[PermView] {
		return ProjectLevelView
	}
	return ProjectLevelNone
}

// permsForProjectLevel 把项目绑定级别换算成台账模块权限（保留其它模块原有勾选）。
func permsForProjectLevel(level string, existing ModulePerms) ModulePerms {
	out := ModulePerms{}
	for k, v := range existing {
		out[k] = v
	}
	switch level {
	case ProjectLevelManage:
		out[ModuleRooms] = PermFull
		out[ModuleTenants] = PermFull
		out[ModuleAnalytics] = PermFull
	case ProjectLevelEdit:
		out[ModuleRooms] = PermEdit
		out[ModuleTenants] = PermEdit
		out[ModuleAnalytics] = PermView
	case ProjectLevelView:
		out[ModuleRooms] = PermView
		out[ModuleTenants] = PermView
		out[ModuleAnalytics] = PermView
	}
	return out
}

// projectMembersByProject 汇总各项目绑定的负责成员：成员行 projects 白名单里包含该项目。
func projectMembersByProject(db *gorm.DB, ledgerID uint) map[string][]projectMemberView {
	out := map[string][]projectMemberView{}
	var members []LedgerMember
	db.Where("org_id = ? AND status = ? AND role <> ?", ledgerID, MemberStatusActive, MemberRoleOwner).
		Order("user_id ASC").Find(&members)
	if len(members) == 0 {
		return out
	}
	type userInfo struct {
		ID          uint
		Username    string
		DisplayName string
	}
	ids := make([]uint, 0, len(members))
	for _, m := range members {
		ids = append(ids, m.UserID)
	}
	var users []userInfo
	db.Table("users").Select("id, username, display_name").Where("id IN ?", ids).Scan(&users)
	byID := make(map[uint]userInfo, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}
	for _, m := range members {
		list := parseProjectList(m.Projects)
		if len(list) == 0 {
			continue
		}
		u := byID[m.UserID]
		level := projectMemberLevel(m.LedgerPerms())
		view := projectMemberView{
			UserID: m.UserID, Username: u.Username, DisplayName: u.DisplayName, Level: level,
		}
		for _, p := range list {
			out[p] = append(out[p], view)
		}
	}
	return out
}

// projectRequest 新增 / 修改项目的入参。
type projectRequest struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Region string `json:"region"`
}

// normalizeProjectRequest 归一化并校验项目字段；返回错误文案（空串=通过）。
func normalizeProjectRequest(req *projectRequest) string {
	req.Name = strings.TrimSpace(req.Name)
	req.Branch = strings.TrimSpace(req.Branch)
	req.Region = strings.TrimSpace(req.Region)
	if req.Name == "" {
		return "项目名称不能为空"
	}
	if len([]rune(req.Name)) > 128 {
		return "项目名称不能超过 128 个字"
	}
	if len([]rune(req.Branch)) > 64 {
		return "公司不能超过 64 个字"
	}
	if len([]rune(req.Region)) > 64 {
		return "区域不能超过 64 个字"
	}
	return ""
}

// ensureProjectsFromRooms 把房源里已有、但项目字典里还没有的项目补建进来（幂等）。
// 公司/区域取该项目下有值的房源（优先保留第一个非空值）。
func ensureProjectsFromRooms(db *gorm.DB, ledgerID uint) error {
	type roomPair struct {
		Project string
		Branch  string
		Region  string
	}
	var pairs []roomPair
	if err := db.Model(&Room{}).
		Select("project, branch, region").
		Where("org_id = ? AND COALESCE(project, '') <> ''", ledgerID).
		Order("id ASC").Scan(&pairs).Error; err != nil {
		return err
	}
	if len(pairs) == 0 {
		return nil
	}
	type meta struct{ branch, region string }
	want := map[string]*meta{}
	order := make([]string, 0)
	for _, p := range pairs {
		name := strings.TrimSpace(p.Project)
		if name == "" {
			continue
		}
		m, ok := want[name]
		if !ok {
			m = &meta{}
			want[name] = m
			order = append(order, name)
		}
		if m.branch == "" && strings.TrimSpace(p.Branch) != "" {
			m.branch = strings.TrimSpace(p.Branch)
		}
		if m.region == "" && strings.TrimSpace(p.Region) != "" {
			m.region = strings.TrimSpace(p.Region)
		}
	}
	if len(order) == 0 {
		return nil
	}
	var existing []Project
	if err := db.Where("org_id = ?", ledgerID).Find(&existing).Error; err != nil {
		return err
	}
	have := map[string]bool{}
	for _, e := range existing {
		have[e.Name] = true
	}
	for _, name := range order {
		if have[name] {
			continue
		}
		m := want[name]
		// FirstOrCreate 防并发重复插入（唯一索引兜底）。
		row := Project{LedgerID: ledgerID, Name: name}
		if err := db.Where("org_id = ? AND name = ?", ledgerID, name).
			Attrs(Project{Branch: m.branch, Region: m.region}).
			FirstOrCreate(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// projectRoomCounts 统计台账内各项目名下的房源数（含归档房源：归档后同样不能误删项目）。
func projectRoomCounts(db *gorm.DB, ledgerID uint) map[string]int64 {
	type row struct {
		Project string
		N       int64
	}
	var rows []row
	db.Model(&Room{}).
		Select("project, count(*) AS n").
		Where("org_id = ? AND COALESCE(project, '') <> ''", ledgerID).
		Group("project").Scan(&rows)
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[strings.TrimSpace(r.Project)] += r.N
	}
	return out
}

func buildProjectView(p Project, count int64, members []projectMemberView) projectView {
	if members == nil {
		members = []projectMemberView{}
	}
	return projectView{
		ID: p.ID, Name: p.Name, Branch: p.Branch, Region: p.Region,
		RoomCount: count, Members: members, UpdatedAt: p.UpdatedAt,
	}
}

// handleProjectList 项目列表（含房源数），打开时顺带补齐历史房源里的项目。
func handleProjectList(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		if err := ensureProjectsFromRooms(db, ledgerID); err != nil {
			response.ErrorInternal(c, "整理项目失败")
			return
		}
		var rows []Project
		if err := db.Where("org_id = ?", ledgerID).Order("name ASC, id ASC").Find(&rows).Error; err != nil {
			response.ErrorInternal(c, "查询项目失败")
			return
		}
		counts := projectRoomCounts(db, ledgerID)
		// 负责成员（账号与权限级别）只给超级管理员看：项目维护页仅超管可见。
		// 普通成员仍可读项目列表（房源表单的项目下拉、筛选需要），但不返回成员信息。
		members := map[string][]projectMemberView{}
		if actor := currentActor(db, c); actor != nil && user.IsSuperAdmin(actor) {
			members = projectMembersByProject(db, ledgerID)
		}
		out := make([]projectView, 0, len(rows))
		for _, p := range rows {
			// 按项目行级权限：受限成员只看到自己授权项目（不影响维护全量项目）。
			if !projectAllowed(db, c, ledgerID, p.Name) {
				continue
			}
			out = append(out, buildProjectView(p, counts[p.Name], members[p.Name]))
		}
		response.Success(c, out)
	}
}

// handleProjectCreate 新增项目。
func handleProjectCreate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		var req projectRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "请填写项目名称")
			return
		}
		if msg := normalizeProjectRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		if !projectAllowed(db, c, ledgerID, req.Name) {
			response.ErrorForbidden(c, "没有该项目的数据权限，不能新建该项目")
			return
		}
		var dup int64
		db.Model(&Project{}).Where("org_id = ? AND name = ?", ledgerID, req.Name).Count(&dup)
		if dup > 0 {
			response.ErrorBadRequest(c, "已存在同名项目「"+req.Name+"」")
			return
		}
		p := Project{LedgerID: ledgerID, Name: req.Name, Branch: req.Branch, Region: req.Region}
		if err := db.Create(&p).Error; err != nil {
			response.ErrorInternal(c, "创建项目失败")
			return
		}
		audit.Log(db, c, "rental_project_create", "project", p.ID, "新增项目 "+p.Name)
		response.Success(c, buildProjectView(p, 0, nil))
	}
}

// handleProjectUpdate 修改项目（名称 / 公司 / 区域），并同步更新该项目下全部房源。
func handleProjectUpdate(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		id, ok := parseUserIDParam(c.Param("id"))
		if !ok {
			response.ErrorBadRequest(c, "无效的项目 ID")
			return
		}
		var p Project
		if err := db.Where("id = ? AND org_id = ?", id, ledgerID).First(&p).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.ErrorNotFound(c, "项目不存在")
				return
			}
			response.ErrorInternal(c, "查询项目失败")
			return
		}
		if !projectAllowed(db, c, ledgerID, p.Name) {
			response.ErrorNotFound(c, "项目不存在")
			return
		}
		var req projectRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "请填写项目名称")
			return
		}
		if msg := normalizeProjectRequest(&req); msg != "" {
			response.ErrorBadRequest(c, msg)
			return
		}
		if req.Name != p.Name && !projectAllowed(db, c, ledgerID, req.Name) {
			response.ErrorForbidden(c, "没有该项目的数据权限，不能把项目改成这个名字")
			return
		}
		if req.Name != p.Name {
			var dup int64
			db.Model(&Project{}).Where("org_id = ? AND name = ? AND id <> ?", ledgerID, req.Name, p.ID).Count(&dup)
			if dup > 0 {
				response.ErrorBadRequest(c, "已存在同名项目「"+req.Name+"」")
				return
			}
		}
		oldName := p.Name
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&Project{}).Where("id = ?", p.ID).Updates(map[string]interface{}{
				"name": req.Name, "branch": req.Branch, "region": req.Region,
			}).Error; err != nil {
				return err
			}
			if req.Name != oldName {
				if err := tx.Model(&Room{}).
					Where("org_id = ? AND project = ?", ledgerID, oldName).
					Update("project", req.Name).Error; err != nil {
					return err
				}
				// 成员的项目白名单里引用的旧项目名一并改名，避免改名后绑定失效。
				if err := renameProjectInMemberScopes(tx, ledgerID, oldName, req.Name); err != nil {
					return err
				}
			}
			// 公司 / 区域以项目维护为准，统一同步到该项目下的全部房源。
			return tx.Model(&Room{}).
				Where("org_id = ? AND project = ?", ledgerID, req.Name).
				Updates(map[string]interface{}{"branch": req.Branch, "region": req.Region}).Error
		})
		if err != nil {
			response.ErrorInternal(c, "保存项目失败")
			return
		}
		audit.Log(db, c, "rental_project_update", "project", p.ID, "修改项目 "+req.Name)
		counts := projectRoomCounts(db, ledgerID)
		members := projectMembersByProject(db, ledgerID)
		p.Name, p.Branch, p.Region = req.Name, req.Branch, req.Region
		response.Success(c, buildProjectView(p, counts[req.Name], members[req.Name]))
	}
}

// handleProjectDelete 删除项目：还有房源在用时拒绝，避免房源项目名变成孤立值。
func handleProjectDelete(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		id, ok := parseUserIDParam(c.Param("id"))
		if !ok {
			response.ErrorBadRequest(c, "无效的项目 ID")
			return
		}
		var p Project
		if err := db.Where("id = ? AND org_id = ?", id, ledgerID).First(&p).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.ErrorNotFound(c, "项目不存在")
				return
			}
			response.ErrorInternal(c, "查询项目失败")
			return
		}
		if !projectAllowed(db, c, ledgerID, p.Name) {
			response.ErrorNotFound(c, "项目不存在")
			return
		}
		counts := projectRoomCounts(db, ledgerID)
		if n := counts[p.Name]; n > 0 {
			response.ErrorBadRequest(c, "该项目下还有 "+itoaUint(uint(n))+" 间房源，请先把这些房源的所属项目改掉后再删除")
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("id = ? AND org_id = ?", p.ID, ledgerID).Delete(&Project{}).Error; err != nil {
				return err
			}
			// 同时把成员白名单里的这个项目移除；清单变空的成员清空权限，避免「空=全部项目」误放开。
			return removeProjectFromMemberScopes(tx, ledgerID, p.Name)
		}); err != nil {
			response.ErrorInternal(c, "删除项目失败")
			return
		}
		audit.Log(db, c, "rental_project_delete", "project", p.ID, "删除项目 "+p.Name)
		response.Success(c, map[string]interface{}{"id": p.ID})
	}
}

// itoaUint 无依赖无符号整数转十进制字符串（项目提示文案用）。
func itoaUint(v uint) string {
	if v == 0 {
		return "0"
	}
	buf := make([]byte, 0, 12)
	for v > 0 {
		buf = append([]byte{byte('0' + v%10)}, buf...)
		v /= 10
	}
	return string(buf)
}

// renameProjectInMemberScopes 项目改名时同步改写成员 projects 白名单里的旧名称。
func renameProjectInMemberScopes(tx *gorm.DB, ledgerID uint, oldName, newName string) error {
	var members []LedgerMember
	if err := tx.Where("org_id = ? AND COALESCE(projects, '') NOT IN ('', '[]', 'null')", ledgerID).
		Find(&members).Error; err != nil {
		return err
	}
	for _, m := range members {
		list := parseProjectList(m.Projects)
		changed := false
		for i := range list {
			if list[i] == oldName {
				list[i] = newName
				changed = true
			}
		}
		if !changed {
			continue
		}
		stored, err := marshalProjectList(list)
		if err != nil {
			return err
		}
		if err := tx.Model(&LedgerMember{}).
			Where("org_id = ? AND user_id = ?", ledgerID, m.UserID).
			Update("projects", stored).Error; err != nil {
			return err
		}
	}
	return nil
}

// removeProjectFromMemberScopes 删除项目时把它从成员白名单里移除；清单变空的成员清空模块权限。
func removeProjectFromMemberScopes(tx *gorm.DB, ledgerID uint, name string) error {
	var members []LedgerMember
	if err := tx.Where("org_id = ? AND COALESCE(projects, '') NOT IN ('', '[]', 'null')", ledgerID).
		Find(&members).Error; err != nil {
		return err
	}
	for _, m := range members {
		list := parseProjectList(m.Projects)
		next := make([]string, 0, len(list))
		changed := false
		for _, p := range list {
			if p == name {
				changed = true
				continue
			}
			next = append(next, p)
		}
		if !changed {
			continue
		}
		stored, err := marshalProjectList(next)
		if err != nil {
			return err
		}
		updates := map[string]interface{}{"projects": stored}
		if len(next) == 0 {
			updates["perms"] = ""
		}
		if err := tx.Model(&LedgerMember{}).
			Where("org_id = ? AND user_id = ?", ledgerID, m.UserID).
			Updates(updates).Error; err != nil {
			return err
		}
	}
	return nil
}

// handleProjectMemberOptions 项目维护页「绑定成员」的候选账号 + 当前账号是否有权绑定。
// 绑定权限与租户权限管理同口径：台账管理者（owner）或有「用户管理」后台权限的管理员。
func handleProjectMemberOptions(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := c.GetUint("userID")
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		canManage := canManageLedger(db, userID, ledgerID)
		if !canManage {
			response.Success(c, map[string]interface{}{
				"can_manage": false,
				"users":      []map[string]interface{}{},
			})
			return
		}
		type userRow struct {
			ID          uint   `json:"id"`
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
		}
		rows := make([]userRow, 0)
		q := db.Table("users").
			Select("id, username, COALESCE(display_name, '') AS display_name").
			Where("status = ? AND role <> ?", UserStatusActive, "tenant")
		// 台账管理者（owner）默认拥有全部项目权限，不作为可绑定候选。
		var ownerID uint
		db.Table("orgs").Select("owner_user_id").Where("id = ?", ledgerID).Scan(&ownerID)
		if ownerID > 0 {
			q = q.Where("id <> ?", ownerID)
		}
		q.Order("username ASC").Scan(&rows)
		users := make([]gin.H, 0, len(rows))
		for _, u := range rows {
			users = append(users, gin.H{"id": u.ID, "username": u.Username, "display_name": u.DisplayName})
		}
		response.Success(c, map[string]interface{}{
			"can_manage": true,
			"users":      users,
		})
	}
}

// handleProjectMemberBind 绑定某个用户到项目，并设置其管理/编辑/只读权限级别。
//
// 现有权限模型是「账号级模块权限 + 项目白名单」：绑定项目 = 把项目名加入
// user_orgs.projects 白名单；级别则写入账号的模块权限（管理=完全、编辑=操作、
// 只读=查看）。同一账号绑定多个项目时权限级别统一生效（取最近一次设置）。
func handleProjectMemberBind(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		actorID := c.GetUint("userID")
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		if !canManageLedger(db, actorID, ledgerID) {
			response.ErrorForbidden(c, "只有台账管理者或用户管理员可以绑定项目成员")
			return
		}
		projectID, ok := parseUserIDParam(c.Param("id"))
		if !ok {
			response.ErrorBadRequest(c, "无效的项目 ID")
			return
		}
		var p Project
		if err := db.Where("id = ? AND org_id = ?", projectID, ledgerID).First(&p).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.ErrorNotFound(c, "项目不存在")
				return
			}
			response.ErrorInternal(c, "查询项目失败")
			return
		}
		if !projectAllowed(db, c, ledgerID, p.Name) {
			response.ErrorNotFound(c, "项目不存在")
			return
		}
		uid, err := strconv.ParseUint(c.Param("uid"), 10, 32)
		if err != nil || uid == 0 {
			response.ErrorBadRequest(c, "无效的用户 ID")
			return
		}
		var req struct {
			Level string `json:"level"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorBadRequest(c, "请选择权限级别")
			return
		}
		level := strings.TrimSpace(req.Level)
		if level != ProjectLevelManage && level != ProjectLevelEdit && level != ProjectLevelView {
			response.ErrorBadRequest(c, "权限级别只能是 管理 / 编辑 / 只读")
			return
		}
		var target struct {
			ID       uint
			Username string
			Role     string
			Status   int
		}
		if err := db.Table("users").Select("id, username, role, status").Where("id = ?", uid).Scan(&target).Error; err != nil || target.ID == 0 {
			response.ErrorBadRequest(c, "用户不存在")
			return
		}
		if target.Role == "tenant" {
			response.ErrorBadRequest(c, "租户账号不能绑定项目")
			return
		}
		if target.Status != UserStatusActive {
			response.ErrorBadRequest(c, "该账号已停用，不能绑定项目")
			return
		}
		m := memberOf(db, uint(uid), ledgerID)
		if m != nil && m.Role == MemberRoleOwner {
			response.ErrorBadRequest(c, "台账管理者默认拥有全部项目权限，无需绑定")
			return
		}
		if m == nil {
			// 单台账模式下所有账号都应是正式成员；历史数据缺失时补一行。
			m = &LedgerMember{LedgerID: ledgerID, UserID: uint(uid), Role: MemberRoleMember, Status: MemberStatusActive}
			if err := db.Create(m).Error; err != nil {
				response.ErrorInternal(c, "绑定成员失败")
				return
			}
		}
		list := parseProjectList(m.Projects)
		found := false
		for _, name := range list {
			if name == p.Name {
				found = true
				break
			}
		}
		if !found {
			list = append(list, p.Name)
		}
		storedProjects, err := marshalProjectList(list)
		if err != nil {
			response.ErrorInternal(c, "绑定成员失败")
			return
		}
		storedPerms, err := marshalPerms(permsForProjectLevel(level, m.LedgerPerms()))
		if err != nil {
			response.ErrorInternal(c, "绑定成员失败")
			return
		}
		if err := db.Model(&LedgerMember{}).
			Where("org_id = ? AND user_id = ?", ledgerID, uint(uid)).
			Updates(map[string]interface{}{
				"status": MemberStatusActive, "projects": storedProjects, "perms": storedPerms,
			}).Error; err != nil {
			response.ErrorInternal(c, "绑定成员失败")
			return
		}
		audit.Log(db, c, "rental_project_member_bind", "project", p.ID,
			fmt.Sprintf("绑定项目成员 %s（%s）", target.Username, projectLevelLabel(level)))
		response.Success(c, map[string]interface{}{
			"project_id": p.ID, "user_id": uint(uid), "level": level,
		})
	}
}

// handleProjectMemberUnbind 解除某用户与项目的绑定。
// 项目白名单移除后若账号不再负责任何项目，则清空其模块权限（避免「空=全部项目」误放开）。
func handleProjectMemberUnbind(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		actorID := c.GetUint("userID")
		ledgerID, ok := writeLedgerID(c)
		if !ok {
			response.ErrorBadRequest(c, "请指定要操作的台账（ledger_id）")
			return
		}
		if !canManageLedger(db, actorID, ledgerID) {
			response.ErrorForbidden(c, "只有台账管理者或用户管理员可以解除项目成员")
			return
		}
		projectID, ok := parseUserIDParam(c.Param("id"))
		if !ok {
			response.ErrorBadRequest(c, "无效的项目 ID")
			return
		}
		var p Project
		if err := db.Where("id = ? AND org_id = ?", projectID, ledgerID).First(&p).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.ErrorNotFound(c, "项目不存在")
				return
			}
			response.ErrorInternal(c, "查询项目失败")
			return
		}
		if !projectAllowed(db, c, ledgerID, p.Name) {
			response.ErrorNotFound(c, "项目不存在")
			return
		}
		uid, err := strconv.ParseUint(c.Param("uid"), 10, 32)
		if err != nil || uid == 0 {
			response.ErrorBadRequest(c, "无效的用户 ID")
			return
		}
		m := memberOf(db, uint(uid), ledgerID)
		if m == nil {
			response.ErrorNotFound(c, "该用户未绑定此项目")
			return
		}
		list := parseProjectList(m.Projects)
		next := make([]string, 0, len(list))
		found := false
		for _, name := range list {
			if name == p.Name {
				found = true
				continue
			}
			next = append(next, name)
		}
		if !found {
			response.ErrorNotFound(c, "该用户未绑定此项目")
			return
		}
		stored, err := marshalProjectList(next)
		if err != nil {
			response.ErrorInternal(c, "解除绑定失败")
			return
		}
		updates := map[string]interface{}{"projects": stored}
		if len(next) == 0 {
			updates["perms"] = ""
		}
		if err := db.Model(&LedgerMember{}).
			Where("org_id = ? AND user_id = ?", ledgerID, uint(uid)).
			Updates(updates).Error; err != nil {
			response.ErrorInternal(c, "解除绑定失败")
			return
		}
		audit.Log(db, c, "rental_project_member_unbind", "project", p.ID,
			fmt.Sprintf("解除项目成员 %d 的绑定", uid))
		response.Success(c, map[string]interface{}{"project_id": p.ID, "user_id": uint(uid)})
	}
}

// currentActor 取当前登录用户行（判定是否超级管理员用）。
func currentActor(db *gorm.DB, c *gin.Context) *database.User {
	uid := c.GetUint("userID")
	if uid == 0 {
		return nil
	}
	var u database.User
	if err := db.First(&u, uid).Error; err != nil {
		return nil
	}
	return &u
}

func setupProjectRoutes(api *gin.RouterGroup, db *gorm.DB) {
	// 项目维护（新增/编辑/删除项目、绑定项目负责成员）仅超级管理员可用；
	// 列表仍对房源模块开放，供房源表单的项目下拉与筛选使用（成员信息仅超管返回）。
	view := requireModule(db, ModuleRooms, PermView)
	edit := requireLedgerModule(db, ModuleRooms, PermEdit)
	full := requireLedgerModule(db, ModuleRooms, PermFull)
	superOnly := user.RequireSuperAdmin(db)
	api.GET("/rental/projects", view, handleProjectList(db))
	api.POST("/rental/projects", superOnly, edit, handleProjectCreate(db))
	api.PUT("/rental/projects/:id", superOnly, edit, handleProjectUpdate(db))
	api.DELETE("/rental/projects/:id", superOnly, full, handleProjectDelete(db))
	// 项目成员绑定：候选账号 / 绑定 / 解绑，同样仅超级管理员可用。
	api.GET("/rental/projects/member-options", superOnly, handleProjectMemberOptions(db))
	api.PUT("/rental/projects/:id/members/:uid", superOnly, handleProjectMemberBind(db))
	api.DELETE("/rental/projects/:id/members/:uid", superOnly, handleProjectMemberUnbind(db))
}
