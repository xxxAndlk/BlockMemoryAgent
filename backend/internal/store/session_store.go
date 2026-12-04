package store

import (
	"context"       // 上下文，贯穿所有数据库调用以支持超时与取消
	"database/sql"  // 标准库 SQL 抽象层
	"encoding/json" // 结构体与 JSONB/JSON 列之间的序列化
	"fmt"           // 格式化错误信息
	"time"          // 时间戳
)

// SessionHistoryRecord 跨会话历史摘要。
// 设计意图: 长期沉淀每次会话的 goal/summary/工具调用结果/调度记忆,供后续会话检索复用。
type SessionHistoryRecord struct {
	SessionID   string           `json:"session_id"`   // 会话唯一标识
	Goal        string           `json:"goal"`         // 会话目标
	Summary     string           `json:"summary"`      // 会话总结
	ToolResults []map[string]any `json:"tool_results"` // 工具调用结果数组
	MetaMemory  []map[string]any `json:"meta_memory"`  // P0-1: MetaAgent 调度记忆
	CreatedAt   time.Time        `json:"created_at"`   // 创建时间
	WorkDir     string           `json:"work_dir"`     // S2: 每会话工作目录(空串=进程默认)
	Status      string           `json:"status"`       // 009: 会话最后一次落库时的状态(running/completed/error/awaiting_clarify/paused_on_child)
	Title       string           `json:"title"`        // 2026-11-26: 轻量模型生成的会话短标题(空串=未生成，前端回落 goal)
	// 会话归属与用途（2026-12-04，SuperAgent 批次 B1）。全部可选，空值 = 旧行为。
	Owner   string `json:"owner,omitempty"`    // 多租户预留（TODO #18-8）
	Kind    string `json:"kind,omitempty"`     // superagent_home = 总管入口；空 = 普通会话
	GroupID string `json:"group_id,omitempty"` // 总管入口所属群（群比会话长命）
	BotID   string `json:"bot_id,omitempty"`   // 私聊会话所属 Bot（批次 E）
}

// SessionEventRecord 会话事件归档记录。
type SessionEventRecord struct {
	SessionID    string    `json:"session_id"`    // 所属会话 ID
	Seq          int64     `json:"seq"`           // 会话内单调序号（TODO #20① append-only 幂等键）；<=0 由 SaveEvents 兜底补号
	Type         string    `json:"type"`          // 事件类型
	Agent        string    `json:"agent"`         // 产生事件的 Agent
	Message      string    `json:"message"`       // 事件消息
	Kind         string    `json:"kind"`          // 事件子类
	Tool         string    `json:"tool"`          // 涉及工具名
	ToolPath     string    `json:"tool_path"`     // 工具调用路径
	ToolOutput   string    `json:"tool_output"`   // 工具输出
	ToolError    string    `json:"tool_error"`    // 工具错误
	Success      bool      `json:"success"`       // 是否成功
	Timestamp    time.Time `json:"timestamp"`     // 事件时间戳
	Prompt       string    `json:"prompt"`        // 提示词
	InputTokens  int       `json:"input_tokens"`  // 输入 token 数
	OutputTokens int       `json:"output_tokens"` // 输出 token 数
	DetailJSON   string    `json:"detail_json"`   // 扩展详情 JSON
}

// SessionStore 是会话历史/事件相关的 PostgreSQL 存储子层。
// 职责: session_history 与 session_events 表的读写。
type SessionStore struct {
	db  *sql.DB // 共享连接池
	log Logger  // 结构化日志器，由 PostgresStore.SetLogger 传播注入；nil 时回退标准库 log
}

// SaveHistory 持久化一次会话的 goal/summary/工具调用结果/调度记忆/工作目录/状态。
// 参数:
//   - ctx: 请求上下文。
//   - rec: 会话历史记录;ToolResults/MetaMemory 为 nil 时补为空数组,保证 JSONB 非 null
//
// 返回: SQL 执行错误。
// 副作用: ON CONFLICT (session_id) DO UPDATE 保证同 session_id 幂等且始终保留最新一轮
// 的 goal/summary/status(009 唯一索引 uniq_session_history_session_id 支撑冲突目标)。
func (s *SessionStore) SaveHistory(ctx context.Context, rec *SessionHistoryRecord) error {
	if rec.ToolResults == nil {
		// 避免写入 null,统一为空数组便于下游读取
		rec.ToolResults = []map[string]any{}
	}
	if rec.MetaMemory == nil {
		rec.MetaMemory = []map[string]any{}
	}
	// 先递归清洗字符串值中的 NUL/非法 UTF-8：jsonb 拒绝  转义与裸 0x00，
	// 工具输出夹带 NUL 会导致整行写入失败（调用方清洗不完整时在此兜底）。
	toolData, err := json.Marshal(sanitizeJSONValue(rec.ToolResults))
	if err != nil {
		return fmt.Errorf("marshal tool_results: %w", err)
	}
	memData, err := json.Marshal(sanitizeJSONValue(rec.MetaMemory))
	if err != nil {
		return fmt.Errorf("marshal meta_memory: %w", err)
	}
	// COALESCE 保证 created_at 为零值时回退到 NOW()
	// title 特例：标题由轻量模型异步生成，可能晚于某轮 SaveHistory 落库——
	// 轮次快照 title 为空时保留库内已生成的标题，不得清空。
	_, err = s.db.ExecContext(ctx, `
			INSERT INTO session_history (session_id, goal, summary, tool_results, meta_memory, created_at, work_dir, status, title,
			                            owner, kind, group_id, bot_id)
			VALUES ($1, $2, $3, $4, $5, COALESCE($6, NOW()), $7, $8, $9, $10, $11, $12, $13)
			ON CONFLICT (session_id) DO UPDATE SET
				goal = EXCLUDED.goal,
				summary = EXCLUDED.summary,
				tool_results = EXCLUDED.tool_results,
				meta_memory = EXCLUDED.meta_memory,
				created_at = EXCLUDED.created_at,
				work_dir = EXCLUDED.work_dir,
				status = EXCLUDED.status,
				title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE session_history.title END,
				owner = CASE WHEN EXCLUDED.owner <> '' THEN EXCLUDED.owner ELSE session_history.owner END,
				kind = EXCLUDED.kind,
				group_id = EXCLUDED.group_id,
				bot_id = EXCLUDED.bot_id
		`, rec.SessionID, sanitizeUTF8(rec.Goal), sanitizeUTF8(rec.Summary), toolData, memData, rec.CreatedAt, sanitizeUTF8(rec.WorkDir), sanitizeUTF8(rec.Status), sanitizeUTF8(rec.Title),
		sanitizeUTF8(rec.Owner), sanitizeUTF8(rec.Kind), sanitizeUTF8(rec.GroupID), sanitizeUTF8(rec.BotID))
	return err
}

// UpdateTitle 只更新会话标题列（轻量模型异步生成标题后的专用通道）。
// 与 UpdateWorkDir 同约定：会话尚未落库时命中 0 行返回 false——调用方不补插，
// 后续 SaveHistory 轮次快照会带上内存中的标题（最终一致）。
func (s *SessionStore) UpdateTitle(ctx context.Context, sessionID, title string) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE session_history SET title = $2 WHERE session_id = $1`,
		sessionID, sanitizeUTF8(title))
	if err != nil {
		return false, fmt.Errorf("update session title: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update session title rows: %w", err)
	}
	return n > 0, nil
}

// UpdateWorkDir 只更新会话的工作目录列。
//
// 与 SaveHistory 的区别：不触碰 goal/summary/status 等列，专供"用户中途改目录"
// 这类单字段更新；返回是否命中行——**会话尚未落过库时（新建后首回合前）会命中 0 行**，
// 调用方应回退 SaveHistory 做全量 upsert 补插入（session_history.goal/summary 均为
// NOT NULL 无默认值，裸 INSERT 会失败，因此不能在这里做 upsert）。
// 参数: ctx 请求上下文; sessionID 会话 ID; workDir 绝对路径（空串=回落进程默认）。
// 返回: 是否命中行; SQL 错误。
func (s *SessionStore) UpdateWorkDir(ctx context.Context, sessionID, workDir string) (bool, error) {
	// 未接线（测试/无 PG）按"未命中"返回：调用方据此走全量 upsert 分支，
	// 与 append 路径的 nil-DB 约定一致，也避免 nil 解引用 panic。
	if s == nil || s.db == nil {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE session_history SET work_dir = $2 WHERE session_id = $1`,
		sessionID, sanitizeUTF8(workDir))
	if err != nil {
		return false, fmt.Errorf("update session work_dir: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update session work_dir rows: %w", err)
	}
	return n > 0, nil
}

// SaveEvents 纯追加写入会话事件（TODO #20① append-only，零物理删除）。
// 旧语义 delete-then-insert 全量覆盖——旧行每轮物理消失，失败轨迹不可 SQL 查回。
// 现语义：按 (session_id, seq) 唯一键 ON CONFLICT DO NOTHING 追加，同快照重放幂等
// （恢复-续跑/每轮全量重存不叠加）；seq<=0 的行（旧调用方）在 tx 内从 MAX(seq)+1 补号。
func (s *SessionStore) SaveEvents(ctx context.Context, sessionID string, events []SessionEventRecord) error {
	// 开启事务保证批量写入原子性
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	// 任何返回路径都回滚；成功提交会覆盖回滚操作
	defer tx.Rollback()

	// 兜底补号水位：调用方未带 seq 时从既有最大值续号（带 seq 的行不受影响）。
	var maxSeq int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM session_events WHERE session_id = $1`, sessionID).Scan(&maxSeq); err != nil {
		return fmt.Errorf("max seq: %w", err)
	}

	// 预编译 INSERT 语句，提升批量写入性能；唯一键 (session_id, seq) 幂等去重。
	stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO session_events (session_id, type, agent, message, kind, tool, tool_path, tool_output, tool_error, success, timestamp, prompt, input_tokens, output_tokens, detail_json, seq)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (session_id, seq) DO NOTHING
		`)
	if err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	defer stmt.Close()

	for _, e := range events {
		seq := e.Seq
		if seq <= 0 {
			maxSeq++
			seq = maxSeq
		} else if seq > maxSeq {
			maxSeq = seq
		}
		// 存储层兜底清洗：调用方未必都做过 sanitize，
		// NUL/非法 UTF-8 会让整批写入被 Postgres 拒绝（22021）。
		_, err := stmt.ExecContext(ctx, sessionID, e.Type, e.Agent, sanitizeUTF8(e.Message), e.Kind, e.Tool, sanitizeUTF8(e.ToolPath), sanitizeUTF8(e.ToolOutput), sanitizeUTF8(e.ToolError), e.Success, e.Timestamp, sanitizeUTF8(e.Prompt), e.InputTokens, e.OutputTokens, sanitizeUTF8(e.DetailJSON), seq)
		if err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
	}
	// 全部执行成功后提交事务
	return tx.Commit()
}

// GetEvents 读取某个会话的全部事件（按时间升序）。
// 参数:
//   - ctx:       请求上下文。
//   - sessionID: 会话 ID。
//
// 返回: 事件切片与 SQL 错误。
// GetEvents 读取某个会话的全部事件（按 seq 升序，TODO #20① 同刻时间戳下确定序）。
func (s *SessionStore) GetEvents(ctx context.Context, sessionID string) ([]SessionEventRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
			SELECT session_id, seq, type, agent, message, kind, tool, tool_path, tool_output, tool_error, success, timestamp, prompt, input_tokens, output_tokens, detail_json
			FROM session_events
			WHERE session_id = $1
			ORDER BY seq ASC
		`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []SessionEventRecord
	for rows.Next() {
		var e SessionEventRecord
		if err := rows.Scan(&e.SessionID, &e.Seq, &e.Type, &e.Agent, &e.Message, &e.Kind, &e.Tool, &e.ToolPath, &e.ToolOutput, &e.ToolError, &e.Success, &e.Timestamp, &e.Prompt, &e.InputTokens, &e.OutputTokens, &e.DetailJSON); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

// sessionScopedTables 列出全部带 session_id 列的会话从属表，会话硬删除逐表清扫。
// agent_events/agent_messages/agent_compress_states 的 session_id 由 agentID 派生
// （MetaAgent agentID==sessionID；子 Agent "session-N/role-K" 取首段），DELETE 按
// session_id 等价即可覆盖该会话的全部子 Agent 行。
var sessionScopedTables = []string{
	"session_history",
	"session_events",
	"session_logs",
	"agent_events",
	"agent_messages",
	"agent_compress_states",
	"agent_tree_nodes",
	"mailbox_messages",
	"session_boards",
	"session_decisions", // 会话决策账本（2026-10-22）：用户显式删会话时级联清理
	"session_directive", // goal/loop 指令模式（2026-10-18，goal.Manager 懒建表）
	"goal_reminders",    // schedule_followup 到期回查（2026-10-18，goal.Manager 懒建表）
	"flow_runs",         // 可视化编排运行（2026-10-18）；其 node_runs 经 run_id 从属，见 DeleteSessionData 前置删除
	"workflow_runs",     // 工作流量产运行（2026-10-16）；其 units 经 run_id 从属，见 DeleteSessionData 前置删除
	// Harness 根治（2026-11-18）三表：用户显式删会话时纳入既有的级联清扫清单
	//（计划 §3.5 要求：新表全部有 owner + 会话删除时纳入既有清理）。
	"logical_tasks",       // 逻辑任务当前投影
	"logical_task_events", // 逻辑任务 append-only 事件
	"action_events",       // Action 阶段事件底账
	// 验收控制面（2026-11-24 WP0）：控制投影 + append-only 运行事件
	"acceptance_controls",
	"acceptance_run_events",
	// 版本化模块契约与阻塞问答（2026-11-24 WP2）
	"module_contracts",
	"module_contract_events",
	"contract_questions",
}

// tableExistsTx 判断表是否存在（to_regclass 对不存在的表返回 NULL）。
// 用途：goal/flow 等子系统的表由各自 Manager 懒建（不在 ensureSchemas 清单内），
// 测试库或未启用子系统的部署可能缺表——硬删会话时应跳过而不是让删除整体失败。
func tableExistsTx(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var reg *string
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
		return false, err
	}
	return reg != nil, nil
}

// DeleteSessionData 硬删除会话的全部持久化数据（sessionScopedTables 逐表 DELETE）。
// 单事务保证一致性；幂等——目标 session 无数据时各 DELETE 影响 0 行，返回 nil。
// 参数:
//   - ctx:       请求上下文。
//   - sessionID: 会话 ID。
//
// 返回: 事务错误（任一表删除失败整体回滚）。
func (s *SessionStore) DeleteSessionData(ctx context.Context, sessionID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	// workflow_units / flow_node_runs 无 session_id 列（经父表外键归属），先按从属删除
	// （FK 顺序：子表先于父表）。
	if ok, err := tableExistsTx(ctx, tx, "workflow_runs"); err != nil {
		return fmt.Errorf("check workflow_runs: %w", err)
	} else if ok {
		if _, err := tx.ExecContext(ctx, `DELETE FROM workflow_units WHERE run_id IN (SELECT id FROM workflow_runs WHERE session_id = $1)`, sessionID); err != nil {
			return fmt.Errorf("delete workflow_units: %w", err)
		}
	}
	if ok, err := tableExistsTx(ctx, tx, "flow_runs"); err != nil {
		return fmt.Errorf("check flow_runs: %w", err)
	} else if ok {
		if _, err := tx.ExecContext(ctx, `DELETE FROM flow_node_runs WHERE run_id IN (SELECT id FROM flow_runs WHERE session_id = $1)`, sessionID); err != nil {
			return fmt.Errorf("delete flow_node_runs: %w", err)
		}
	}
	for _, table := range sessionScopedTables {
		// 表名为编译期常量清单，非用户输入，直接内插安全。
		// 未建表的子系统（goal/flow 懒建）跳过，不阻断删除。
		ok, err := tableExistsTx(ctx, tx, table)
		if err != nil {
			return fmt.Errorf("check %s: %w", table, err)
		}
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE session_id = $1`, sessionID); err != nil {
			return fmt.Errorf("delete %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// RecentHistories 返回最近 limit 条会话历史 (按时间倒序)。
// 参数:
//   - ctx:   请求上下文。
//   - limit: 返回上限,<=0 时默认 10
//
// 返回: 会话历史切片与 SQL 错误。
// 设计意图: 给新会话提供"最近发生过什么"的上下文。
func (s *SessionStore) RecentHistories(ctx context.Context, limit int) ([]*SessionHistoryRecord, error) {
	if limit <= 0 {
		// 兜底默认值
		limit = 10
	}
	// 查询最近 limit 条历史，按创建时间倒序
	rows, err := s.db.QueryContext(ctx, `
			SELECT session_id, goal, summary, tool_results, meta_memory, created_at, work_dir, status, title,
			       owner, kind, group_id, bot_id
			FROM session_history
			ORDER BY created_at DESC
			LIMIT $1
		`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*SessionHistoryRecord
	for rows.Next() {
		var r SessionHistoryRecord
		var toolRaw, memRaw []byte
		if err := rows.Scan(&r.SessionID, &r.Goal, &r.Summary, &toolRaw, &memRaw, &r.CreatedAt, &r.WorkDir, &r.Status, &r.Title,
			&r.Owner, &r.Kind, &r.GroupID, &r.BotID); err != nil {
			// 单行扫描失败跳过
			continue
		}
		// 仅在非空时反序列化 tool_results / meta_memory
		if len(toolRaw) > 0 {
			if err := json.Unmarshal(toolRaw, &r.ToolResults); err != nil {
				logError(s.log, ctx, fmt.Sprintf("[store] unmarshal session_history.tool_results failed: session=%s", r.SessionID), err)
			}
		}
		if len(memRaw) > 0 {
			if err := json.Unmarshal(memRaw, &r.MetaMemory); err != nil {
				logError(s.log, ctx, fmt.Sprintf("[store] unmarshal session_history.meta_memory failed: session=%s", r.SessionID), err)
			}
		}
		out = append(out, &r)
	}
	return out, nil
}

// GetHistoryByID 按 session_id 查询单条会话历史。
// 设计意图: 内存中只保留最近 N 条会话,旧会话从 DB 按需查。
// 参数:
//   - ctx: 上下文。
//   - id:  会话 ID (session-N)。
//
// 返回: 历史记录指针; 未找到返回 (nil, nil)。
// SessionGoalByGroup 取某个群最近一条会话的 goal（自动命名种子）：群会话是"这个群在做什么"
// 的原始表述，没有会话就返回空串（调用方回落到群名/目录）。
func (s *SessionStore) SessionGoalByGroup(ctx context.Context, groupID string) (string, error) {
	if s.db == nil || groupID == "" {
		return "", nil
	}
	var goal string
	err := s.db.QueryRowContext(ctx, `
		SELECT goal FROM session_history
		 WHERE group_id = $1 AND goal <> ''
		 ORDER BY created_at DESC LIMIT 1`, groupID).Scan(&goal)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("session goal by group %s: %w", groupID, err)
	}
	return goal, nil
}

func (s *SessionStore) GetHistoryByID(ctx context.Context, id string) (*SessionHistoryRecord, error) {
	var r SessionHistoryRecord
	var toolRaw, memRaw []byte
	err := s.db.QueryRowContext(ctx, `
			SELECT session_id, goal, summary, tool_results, meta_memory, created_at, work_dir, status, title,
			       owner, kind, group_id, bot_id
			FROM session_history
			WHERE session_id = $1
		`, id).Scan(&r.SessionID, &r.Goal, &r.Summary, &toolRaw, &memRaw, &r.CreatedAt, &r.WorkDir, &r.Status, &r.Title,
		&r.Owner, &r.Kind, &r.GroupID, &r.BotID)
	if err == sql.ErrNoRows {
		// 未找到是正常情况
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(toolRaw) > 0 {
		if err := json.Unmarshal(toolRaw, &r.ToolResults); err != nil {
			logError(s.log, ctx, fmt.Sprintf("[store] unmarshal session_history.tool_results failed: session=%s", r.SessionID), err)
		}
	}
	if len(memRaw) > 0 {
		if err := json.Unmarshal(memRaw, &r.MetaMemory); err != nil {
			logError(s.log, ctx, fmt.Sprintf("[store] unmarshal session_history.meta_memory failed: session=%s", r.SessionID), err)
		}
	}
	return &r, nil
}
