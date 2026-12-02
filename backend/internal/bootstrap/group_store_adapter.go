// group_store_adapter.go 把 store 包的函数式 API 适配成 server.GroupStore 接口。
//
// **为什么需要这层**：store 包是一堆自由函数（`store.GetBotGroup(ctx, db, ...)`），
// server 包要的是一个接口（便于测试注入假实现）。直接让 server 拿 *sql.DB 会让
// HTTP 层长出 SQL，也无法在测试里不连库就跑 handler。
//
// 与 bots.go 的 botStoreAdapter 同构：适配层只转发，不做业务判断——判断留在
// store（数据约束）与 handler（HTTP 语义）两侧。
package bootstrap

import (
	"context"
	"database/sql"

	"github.com/blockmemory/agent/backend/internal/store"
)

// groupStoreAdapter 实现 server.GroupStore。
type groupStoreAdapter struct {
	db *sql.DB
}

func (a *groupStoreAdapter) ListBotGroups(ctx context.Context, owner string, includeArchived bool) ([]store.BotGroupRow, error) {
	return store.ListBotGroups(ctx, a.db, owner, includeArchived)
}

func (a *groupStoreAdapter) ListBotGroupsByWorkDir(ctx context.Context, owner, workDir string) ([]store.BotGroupRow, error) {
	return store.ListBotGroupsByWorkDir(ctx, a.db, owner, workDir)
}

func (a *groupStoreAdapter) GetBotGroup(ctx context.Context, owner, id string) (store.BotGroupRow, bool, error) {
	return store.GetBotGroup(ctx, a.db, owner, id)
}

func (a *groupStoreAdapter) InsertBotGroup(ctx context.Context, g store.BotGroupRow) error {
	return store.InsertBotGroup(ctx, a.db, g)
}

func (a *groupStoreAdapter) ArchiveBotGroup(ctx context.Context, owner, id string) error {
	return store.ArchiveBotGroup(ctx, a.db, owner, id)
}

func (a *groupStoreAdapter) UpdateBotGroup(ctx context.Context, owner, id string, patch store.BotGroupPatch) error {
	return store.UpdateBotGroup(ctx, a.db, owner, id, patch)
}

func (a *groupStoreAdapter) ListGroupMembers(ctx context.Context, groupID string) ([]store.BotGroupMemberRow, error) {
	return store.ListGroupMembers(ctx, a.db, groupID)
}

func (a *groupStoreAdapter) AddGroupMember(ctx context.Context, groupID, botID, owner, role string) error {
	return store.AddGroupMember(ctx, a.db, groupID, botID, owner, role)
}

func (a *groupStoreAdapter) RemoveGroupMember(ctx context.Context, groupID, botID string) error {
	return store.RemoveGroupMember(ctx, a.db, groupID, botID)
}

func (a *groupStoreAdapter) SetGroupRouter(ctx context.Context, owner, groupID, botID string) error {
	return store.SetGroupRouter(ctx, a.db, owner, groupID, botID)
}
