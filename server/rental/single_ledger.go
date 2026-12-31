// single_ledger.go — 公司宿舍场景的「单台账」模式（2026-12-31）。
//
// 背景：系统原本是「个人台账 + 共同台账」的多台账模型，顶栏有台账切换器、
// 新建共同台账、邀请链接、待接受邀请等一整套流程。公司宿舍实际上只有**一个**
// 台账，所有房源、住宿员工、费用项都在这一个台账里；成员权限则由管理员在
// 「用户管理」页按人勾选，不需要邀请/接受的两步流程。
//
// 做法：用 SingleLedgerMode 开关把后端口径收敛到「默认台账」：
//   - 默认台账 = 最早的一条 kind=shared 台账（生产库即承载全部宿舍数据的那条）；
//     新库首次启动会自动建一条名为「公司宿舍台账」的 shared 台账，管理者为首个管理员。
//   - 每个非租户账号创建时自动加入默认台账（status=active、权限为空，由管理员授权）。
//   - 所有业务请求（无论 ?ledger_id 传什么）都解析到默认台账；/rental/ledgers/mine
//     只返回默认台账一条，因此前端不再需要切换器，也不会误写进个人台账。
//   - 拥有「用户管理」后台权限的管理员可以直接给默认台账的成员授权，
//     不必是台账 owner。
//
// 保留底层 orgs / user_orgs 表与多台账模型：把 SingleLedgerMode 设为 false
// 即可恢复原来的多台账行为，不需要迁移数据。
package rental

import (
	"smallgo/server/database"
	"smallgo/server/user"

	"gorm.io/gorm"
)

// SingleLedgerMode 是否启用「只有一个默认台账」模式。
// 生产口径为 true；测试环境在 setupEnv 里显式关掉，以保持既有多台账用例语义。
var SingleLedgerMode = true

// SetSingleLedgerMode 供单台账专项测试临时切换，返回的闭包恢复原值。
func SetSingleLedgerMode(enabled bool) func() {
	prev := SingleLedgerMode
	SingleLedgerMode = enabled
	return func() { SingleLedgerMode = prev }
}

// DefaultLedgerName 是单台账模式下默认台账的展示名。
const DefaultLedgerName = "公司宿舍台账"

// defaultLedger 取默认台账：最早的共同台账；没有共同台账时退回最早的一条台账。
func defaultLedger(db *gorm.DB) *Ledger {
	var l Ledger
	if err := db.Where("kind = ?", LedgerKindShared).Order("id ASC").First(&l).Error; err == nil {
		return &l
	}
	if err := db.Order("id ASC").First(&l).Error; err == nil {
		return &l
	}
	return nil
}

// bootstrapDefaultLedger 保证默认台账存在（幂等）。新库首个账号注册时由创建钩子触发。
func bootstrapDefaultLedger(db *gorm.DB) (*Ledger, error) {
	if l := defaultLedger(db); l != nil {
		return l, nil
	}
	var owner database.User
	if err := db.Where("role = ?", "admin").Order("id ASC").First(&owner).Error; err != nil {
		if err := db.Order("id ASC").First(&owner).Error; err != nil {
			return nil, err
		}
	}
	perms, err := marshalPerms(fullPerms())
	if err != nil {
		return nil, err
	}
	l := Ledger{
		Name: DefaultLedgerName, Kind: LedgerKindShared,
		OwnerUserID: owner.ID, CreatedBy: owner.ID,
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&l).Error; err != nil {
			return err
		}
		return tx.Create(&LedgerMember{
			LedgerID: l.ID, UserID: owner.ID,
			Role: MemberRoleOwner, Status: MemberStatusActive, Perms: perms,
		}).Error
	})
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// ensureSingleLedgerMember 保证用户是默认台账的正式成员（幂等）。
// 新成员默认**无任何模块权限**，由管理员在「用户管理」页按人授权；
// 已有成员的角色、权限与项目范围原样保留（只把非 active 的邀请状态扶正）。
// 租户不加入台账（与注册钩子口径一致）。
func ensureSingleLedgerMember(db *gorm.DB, userID uint) (*Ledger, error) {
	if userRole(db, userID) == user.RoleTenant {
		return nil, nil
	}
	l, err := bootstrapDefaultLedger(db)
	if err != nil {
		return nil, err
	}
	m := memberOf(db, userID, l.ID)
	if m != nil {
		if m.Role == MemberRoleOwner || m.Status == MemberStatusActive {
			return l, nil
		}
		if err := db.Model(&LedgerMember{}).
			Where("org_id = ? AND user_id = ?", l.ID, userID).
			Update("status", MemberStatusActive).Error; err != nil {
			return nil, err
		}
		return l, nil
	}
	if err := db.Create(&LedgerMember{
		LedgerID: l.ID, UserID: userID,
		Role: MemberRoleMember, Status: MemberStatusActive,
	}).Error; err != nil {
		return nil, err
	}
	return l, nil
}

// canManageLedger 能否管理该台账的成员与权限。
// 单台账模式下，除了台账 owner，凡是有「用户管理」后台权限的管理员也可在
// 用户管理页直接给成员授权（否则委派的管理员能进用户管理页却改不了权限）。
func canManageLedger(db *gorm.DB, userID, ledgerID uint) bool {
	if isLedgerOwner(db, userID, ledgerID) {
		return true
	}
	if !SingleLedgerMode {
		return false
	}
	if d := defaultLedger(db); d == nil || d.ID != ledgerID {
		return false
	}
	var u database.User
	if err := db.First(&u, userID).Error; err != nil {
		return false
	}
	// 超级管理员：单台账模式下项目维护与成员绑定统一由超管管理（2026-12-31）。
	if user.IsSuperAdmin(&u) {
		return true
	}
	return user.HasAdminPerm(&u, user.AdminPermUsers)
}
