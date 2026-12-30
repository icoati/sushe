// project_scope.go — 台账内「按项目」行级权限（2026-12-30）。
//
// 背景：一个公司台账里往往有多个分公司 / 项目（如 食品分公司、保安分公司，
// 下面再挂「北京联通大厦」「东海中心002」等项目）。管理者希望同一个台账内
// 不同的人只看到、只改到自己负责的项目，而不是「要么全看、要么全不看」。
//
// 模型：
//   - 权限仍以「成员行」为载体（user_orgs），新增 projects 列存**项目白名单**
//     （JSON 数组，如 ["北京联通大厦","东海中心002"]）；
//   - 列空 / 空数组 = 不限项目（看全部）——管理者恒为不限，与既有行为完全一致；
//   - 列非空 = 受限成员：在该台账内只看得到、只写得进 project 命中白名单的数据；
//     未填项目的旧数据对受限成员不可见（宁可少看，也不能把没归属的数据漏出去）。
//
// 作用范围（当前启用的宿舍业务）：
//   - 房源（rooms.project）、租赁合同（leases.project）自带 project 列，直接过滤；
//   - 员工/床位/费用项等通过 room_id（或 lease_id）挂在房间/合同上，用子查询收窄；
//   - 宿舍汇总（总览）与按维度拆分的统计口径同步按项目收窄；
//   - 写入按**对象所属项目**复核：改/删别项目的行按「不存在」处理（404），
//     新建/改挂到别项目直接 403；受限成员仅授权一个项目时，新建留空自动归到该项目；
//   - 批量导入（CSV/XLSX/批量入库）对受限成员一律拒绝：导入行无法逐行保证归属，
//     宁可让他们逐条录入（提示文案写明了原因）。
//
// 未覆盖：抄表 / 账单 / 收款 / 合同附件等模块在本改造里已从界面关闭，且受限成员
// 也不可能通过界面拿到这些模块的权限勾选（被开关裁掉），因此不做行级处理；
// 若将来重新打开这些模块，需要把 applyRoomRefScope 接到对应查询上。
package rental

import (
	"encoding/json"
	"strings"

	"smallgo/server/response"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// projectScopeContextKey 本次请求的项目范围缓存（map[ledgerID][]project）。
const projectScopeContextKey = "rentalProjectScopes"

// maxProjectScopeItems 单个成员最多可授权的项目数（防脏数据塞爆）。
const maxProjectScopeItems = 64

// ---------------------------------------------------------------------------
// 存取：成员行 projects 列
// ---------------------------------------------------------------------------

// parseProjectList 解析成员行 projects 列（JSON 数组）；空/非法一律当「不限」。
func parseProjectList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return normalizeProjectList(list)
}

// normalizeProjectList 去空白、去重、丢掉空串与超长项，保持输入顺序。
func normalizeProjectList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		if len([]rune(p)) > 128 {
			p = string([]rune(p)[:128])
		}
		seen[p] = true
		out = append(out, p)
		if len(out) >= maxProjectScopeItems {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// marshalProjectList 序列化成存库 JSON；空列表存空串（= 不限）。
func marshalProjectList(in []string) (string, error) {
	list := normalizeProjectList(in)
	if len(list) == 0 {
		return "", nil
	}
	buf, err := json.Marshal(list)
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// memberProjectScope 用户在某台账的项目白名单：
//   - 台账管理者 / 正式成员且未设置白名单 → (nil, false) 不受限；
//   - 正式成员且白名单非空 → (projects, true) 受限；
//   - 非成员（或非正式成员）由台账门禁另行拦截，这里按不受限处理，避免重复报错。
func memberProjectScope(db *gorm.DB, userID, ledgerID uint) ([]string, bool) {
	m := activeMemberOf(db, userID, ledgerID)
	if m == nil || m.Role == MemberRoleOwner {
		return nil, false
	}
	projects := parseProjectList(m.Projects)
	if len(projects) == 0 {
		return nil, false
	}
	return projects, true
}

// ---------------------------------------------------------------------------
// 请求级缓存与判定
// ---------------------------------------------------------------------------

// requestProjectScopes 本次请求内、每个受限台账的项目白名单。
// 结果放进 gin context，同一次请求里多次取用不重复查库。
func requestProjectScopes(db *gorm.DB, c *gin.Context) map[uint][]string {
	if v, ok := c.Get(projectScopeContextKey); ok {
		if m, ok2 := v.(map[uint][]string); ok2 {
			return m
		}
	}
	scopes := map[uint][]string{}
	userID := c.GetUint("userID")
	for _, id := range visibleLedgerIDs(c) {
		if projects, restricted := memberProjectScope(db, userID, id); restricted {
			scopes[id] = projects
		}
	}
	c.Set(projectScopeContextKey, scopes)
	return scopes
}

// projectInList 项目名是否在白名单里（已去除首尾空白）。
func projectInList(list []string, project string) bool {
	project = strings.TrimSpace(project)
	for _, p := range list {
		if p == project {
			return true
		}
	}
	return false
}

// projectAllowed 本次请求在该台账能否访问指定项目的数据。
// 不受限的台账恒为 true；受限台账要求 project 命中白名单（空项目不命中）。
func projectAllowed(db *gorm.DB, c *gin.Context, ledgerID uint, project string) bool {
	projects, restricted := requestProjectScopes(db, c)[ledgerID]
	if !restricted {
		return true
	}
	return projectInList(projects, project)
}

// requireProjectAccess 写入前按对象所属项目复核；不在授权范围时写出 403 并返回 false。
func requireProjectAccess(db *gorm.DB, c *gin.Context, ledgerID uint, project string) bool {
	if projectAllowed(db, c, ledgerID, project) {
		return true
	}
	response.ErrorForbidden(c, "没有该项目的数据权限（仅限已授权项目："+strings.Join(requestProjectScopes(db, c)[ledgerID], "、")+"）")
	return false
}

// normalizeProjectForWrite 归一化并校验写入时的项目值（新建房源 / 合同，改挂项目）。
//   - 不受限：原样 trim 后返回；
//   - 受限：留空且只授权了一个项目 → 自动归到该项目；其余留空或不在白名单 → 拒绝
//     （留空多项目时 400 提示填写，越界 403）。
func normalizeProjectForWrite(db *gorm.DB, c *gin.Context, ledgerID uint, project string) (string, bool) {
	project = strings.TrimSpace(project)
	projects, restricted := requestProjectScopes(db, c)[ledgerID]
	if !restricted {
		return project, true
	}
	if project == "" {
		if len(projects) == 1 {
			return projects[0], true
		}
		response.ErrorBadRequest(c, "请填写所属项目（仅可填报已授权项目："+strings.Join(projects, "、")+"）")
		return "", false
	}
	if !projectInList(projects, project) {
		response.ErrorForbidden(c, "没有该项目的数据权限（仅限已授权项目："+strings.Join(projects, "、")+"）")
		return "", false
	}
	return project, true
}

// rejectProjectScopedBulk 批量导入 / 批量入库的入口闸：受限成员一律拒绝。
// 返回 true 表示已写出错误响应，调用方直接 return。
func rejectProjectScopedBulk(db *gorm.DB, c *gin.Context) bool {
	ledgerID, ok := writeLedgerID(c)
	if !ok {
		return false
	}
	if _, restricted := requestProjectScopes(db, c)[ledgerID]; !restricted {
		return false
	}
	response.ErrorForbidden(c, "按项目授权的账号不能批量导入，请逐条录入")
	return true
}

// ---------------------------------------------------------------------------
// 查询收窄：SQL 条件构造
// ---------------------------------------------------------------------------

// projectScopeCondition 构造「org_id + project」范围条件（table 需自带 org_id 与
// project 两列，如 rooms / leases）。返回空串表示本次请求不受项目限制。
//
// 跨台账时的口径：未受限的台账整表放行；受限的台账按 (org_id = ? AND project IN ?)
// 精确命中，两者取 OR。
func projectScopeCondition(db *gorm.DB, c *gin.Context) (string, []any) {
	scopes := requestProjectScopes(db, c)
	if len(scopes) == 0 {
		return "", nil
	}
	ids := visibleLedgerIDs(c)
	unrestricted := make([]uint, 0, len(ids))
	parts := make([]string, 0, len(scopes)+1)
	args := make([]any, 0, len(scopes)*2+1)
	for _, id := range ids {
		if _, restricted := scopes[id]; restricted {
			continue
		}
		unrestricted = append(unrestricted, id)
	}
	if len(unrestricted) > 0 {
		parts = append(parts, "org_id IN ?")
		args = append(args, unrestricted)
	}
	for _, id := range ids {
		projects, restricted := scopes[id]
		if !restricted {
			continue
		}
		parts = append(parts, "(org_id = ? AND COALESCE(project, '') IN ?)")
		args = append(args, id, projects)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// applyProjectColumnScope 给**自带 project 列**的表（rooms / leases）加项目范围过滤。
// 不受限时原样返回。
func applyProjectColumnScope(q *gorm.DB, c *gin.Context, db *gorm.DB) *gorm.DB {
	cond, args := projectScopeCondition(db, c)
	if cond == "" {
		return q
	}
	return q.Where(cond, args...)
}

// projectRoomSubquery 返回「本次请求可见项目的房间 id」子查询（不含 SELECT 关键字）。
func projectRoomSubquery(db *gorm.DB, c *gin.Context) (string, []any) {
	cond, args := projectScopeCondition(db, c)
	if cond == "" {
		return "", nil
	}
	return "SELECT id FROM rooms WHERE " + cond, args
}

// projectLeaseSubquery 返回「本次请求可见项目的合同 id」子查询。
func projectLeaseSubquery(db *gorm.DB, c *gin.Context) (string, []any) {
	cond, args := projectScopeCondition(db, c)
	if cond == "" {
		return "", nil
	}
	return "SELECT id FROM leases WHERE " + cond, args
}

// applyRoomRefScope 给通过 room_id 挂在房间上的表（tenants / beds 等）加项目过滤。
// col 是表里的房间外键列名（通常是 room_id）。
func applyRoomRefScope(q *gorm.DB, c *gin.Context, db *gorm.DB, col string) *gorm.DB {
	sub, args := projectRoomSubquery(db, c)
	if sub == "" {
		return q
	}
	return q.Where(col+" IN ("+sub+")", args...)
}

// applyTenantRefScope 给通过 tenant_id 挂在员工上的表（如住户成员）加项目过滤。
func applyTenantRefScope(q *gorm.DB, c *gin.Context, db *gorm.DB, col string) *gorm.DB {
	roomSub, args := projectRoomSubquery(db, c)
	if roomSub == "" {
		return q
	}
	return q.Where(col+" IN (SELECT id FROM tenants WHERE room_id IN ("+roomSub+"))", args...)
}

// applyCostItemScope 费用项的项目过滤：优先按所属房间，只挂合同的按合同。
func applyCostItemScope(q *gorm.DB, c *gin.Context, db *gorm.DB) *gorm.DB {
	roomSub, roomArgs := projectRoomSubquery(db, c)
	if roomSub == "" {
		return q
	}
	leaseSub, leaseArgs := projectLeaseSubquery(db, c)
	args := make([]any, 0, len(roomArgs)+len(leaseArgs))
	args = append(args, roomArgs...)
	args = append(args, leaseArgs...)
	return q.Where(
		"(room_id IN ("+roomSub+") OR (room_id = 0 AND lease_id IN ("+leaseSub+")))",
		args...)
}

// ---------------------------------------------------------------------------
// 单条对象的项目判定（按 ID 取数后的复核）
// ---------------------------------------------------------------------------

// roomProjectOf 取房间的项目名（房间不存在 / 无项目返回空串）。
func roomProjectOf(db *gorm.DB, roomID uint) string {
	if roomID == 0 {
		return ""
	}
	var p string
	db.Model(&Room{}).Select("project").Where("id = ?", roomID).Scan(&p)
	return strings.TrimSpace(p)
}

// leaseProjectOf 取合同的项目名。
func leaseProjectOf(db *gorm.DB, leaseID uint) string {
	if leaseID == 0 {
		return ""
	}
	var p string
	db.Model(&Lease{}).Select("project").Where("id = ?", leaseID).Scan(&p)
	return strings.TrimSpace(p)
}

// leaseBindable 房间要绑定的合同是否落在本次请求的项目范围内（不受限恒 true）。
func leaseBindable(db *gorm.DB, c *gin.Context, ledgerID, leaseID uint) bool {
	if leaseID == 0 {
		return true
	}
	return projectAllowed(db, c, ledgerID, leaseProjectOf(db, leaseID))
}

// tenantProjectOf 取员工所属房间的项目名（员工未绑房间返回空串）。
func tenantProjectOf(db *gorm.DB, tenant *Tenant) string {
	if tenant == nil {
		return ""
	}
	return roomProjectOf(db, tenant.RoomID)
}

// tenantProjectAllowed 员工是否落在本次请求的项目范围内（按所属房间的项目）。
func tenantProjectAllowed(db *gorm.DB, c *gin.Context, tenant *Tenant) bool {
	if tenant == nil {
		return false
	}
	return projectAllowed(db, c, tenant.LedgerID, tenantProjectOf(db, tenant))
}

// costItemProject 费用项所属项目：优先房间，其次合同。
func costItemProject(db *gorm.DB, item *CostItem) string {
	if item == nil {
		return ""
	}
	if item.RoomID > 0 {
		return roomProjectOf(db, item.RoomID)
	}
	if item.LeaseID > 0 {
		return leaseProjectOf(db, item.LeaseID)
	}
	return ""
}

// bedProject 床位所属项目（按所属房间）。
func bedProject(db *gorm.DB, bed *Bed) string {
	if bed == nil {
		return ""
	}
	return roomProjectOf(db, bed.RoomID)
}
