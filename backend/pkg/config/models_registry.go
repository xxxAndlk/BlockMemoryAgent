package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blockmemory/agent/backend/pkg/types"
)

// models.json：模型注册表——LLM 连接参数（provider/model/api_key/base_url）与
// 角色绑定（role_bindings）的持久化文件，与 roles.yaml 同目录。
// 设计意图：连接参数与角色解耦。roles.yaml 角色以 model_ref 引用 models[].id；
// 换 key/换端点只改本文件，ModelFactory 通过 mtime 检查热更新（免重启）；
// 运行时切换角色模型（TUI /model、Web 选择器）持久化到 role_bindings。
// 本文件可手改：保存走临时文件+rename 原子写；程序外编辑后下次访问自动重载。

// RoleBinding 单个角色的模型绑定记录（运行时切换的持久化形态）。
type RoleBinding struct {
	// ModelID 绑定的模型条目 ID（models[].id）。
	ModelID string `json:"model_id"`
	// Thinking 思考强度覆盖（off/low/medium/high）；空 = 跟随角色 roles.yaml 配置。
	Thinking string `json:"thinking,omitempty"`
	// Fallback 备胎链（TODO 第15项 T17）：主模型调用出错（非 ctx 取消）时依序降级的
	// 模型条目 ID 列表。空 = 无备胎（现状）。手改 models.json 配置；运行时切换通道
	// 不写本字段（换主模型不影响已配置的备胎链）。
	Fallback []string `json:"fallback,omitempty"`
	// AppliedAt 应用时间（记录用，不参与逻辑）。
	AppliedAt *time.Time `json:"applied_at,omitempty"`
}

// ModelsRegistryFile models.json 的文件结构。
type ModelsRegistryFile struct {
	// Models 可选模型清单。
	Models []types.ModelEntry `json:"models"`
	// RoleBindings roleID → 绑定记录。roleID 取值与 ModelFactory 缓存键一致：
	// "meta"/"domain"/"lightweight" 或 fixed_roles[].id。
	RoleBindings map[string]RoleBinding `json:"role_bindings,omitempty"`
}

// ResolveModelEntryEnv 展开条目连接字段里的 ${ENV} / ${ENV:"default"}。
// 文件注册表在加载期调用；数据库注册表保留原文（避免把解析后的明文 Key 写回），
// 由 ModelFactory.applyModelEntry 在每次构造客户端前解析。
func ResolveModelEntryEnv(e types.ModelEntry) types.ModelEntry {
	e.Model = resolveEnv(e.Model)
	e.APIKey = resolveEnv(e.APIKey)
	e.BaseURL = resolveEnv(e.BaseURL)
	return e
}

// LoadModelsRegistry 从指定路径加载模型注册表。
//
// 文件不存在返回 (nil, nil)（角色走 model_ref/内联配置时无影响，仅绑定不可用）；
// JSON 损坏或校验失败返回 error（model_ref 引用缺失会导致角色不可解析，应暴露）。
// model/api_key/base_url 过 resolveEnv 展开（${ENV} / ${ENV:"default"}）。
func LoadModelsRegistry(path string) (*ModelsRegistryFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read models registry %s: %w", path, err)
	}
	// 空文件（0 字节 / 只有空白）算"空注册表"，不算损坏：安装器/向导可能先落一个空占位
	// 文件。此前这里 json.Unmarshal 直接报 "unexpected end of JSON input" → NewRegistryStore
	// 失败 → bootstrap 拿不到注册表（registry=nil）→ 模型页新增模型恒报"模型注册表未启用"
	//（2026-11-18 实测事故）。
	if len(bytes.TrimSpace(data)) == 0 {
		return &ModelsRegistryFile{}, nil
	}
	var f ModelsRegistryFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("unmarshal models registry %s: %w", path, err)
	}
	for i := range f.Models {
		f.Models[i] = ResolveModelEntryEnv(f.Models[i])
	}
	// 单条不合法（典型：model 写成 ${某环境变量} 而该变量没配）**不废掉整份注册表**——
	// 否则一个占位条目会让所有角色都"模型不在注册表中"。这里剔除坏条目并告警。
	kept := f.Models[:0]
	for _, e := range f.Models {
		if e.ID == "" || e.Provider == "" || e.Model == "" || e.MaxOutputTokens < 0 {
			log.Printf("[models_registry] 跳过不合法条目 %q（provider=%q model=%q）", e.ID, e.Provider, e.Model)
			continue
		}
		kept = append(kept, e)
	}
	f.Models = kept
	if err := f.Validate(); err != nil {
		return nil, fmt.Errorf("invalid models registry %s: %w", path, err)
	}
	return &f, nil
}

// Validate 校验条目完整性：id 唯一非空、provider/model 非空。
// api_key 允许为空（切换到该条目时由 SwitchModel 拒绝并提示）。
func (f *ModelsRegistryFile) Validate() error {
	seen := make(map[string]bool, len(f.Models))
	for i, e := range f.Models {
		if e.ID == "" {
			return fmt.Errorf("models[%d]: id 为空", i)
		}
		if seen[e.ID] {
			return fmt.Errorf("models[%d]: id %q 重复", i, e.ID)
		}
		seen[e.ID] = true
		if e.Provider == "" {
			return fmt.Errorf("model %q: provider 为空", e.ID)
		}
		if e.Model == "" {
			return fmt.Errorf("model %q: model 为空", e.ID)
		}
		if e.MaxOutputTokens < 0 {
			return fmt.Errorf("model %q: max_output_tokens 为负 (%d)", e.ID, e.MaxOutputTokens)
		}
	}
	for roleID, b := range f.RoleBindings {
		if roleID == "" {
			return fmt.Errorf("role_bindings: 角色 ID 为空")
		}
		if b.ModelID == "" {
			return fmt.Errorf("role_bindings[%s]: model_id 为空", roleID)
		}
		seenFB := make(map[string]bool, len(b.Fallback))
		for _, id := range b.Fallback {
			if id == "" {
				return fmt.Errorf("role_bindings[%s]: fallback 含空条目", roleID)
			}
			if id == b.ModelID {
				return fmt.Errorf("role_bindings[%s]: fallback 不能与主模型 %q 相同", roleID, id)
			}
			if seenFB[id] {
				return fmt.Errorf("role_bindings[%s]: fallback 条目 %q 重复", roleID, id)
			}
			seenFB[id] = true
		}
	}
	return nil
}

// Save 原子写入注册表文件（临时文件 + rename，Windows 下 rename 前先移除旧文件，0600）。
func (f *ModelsRegistryFile) Save(path string) error {
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal models registry: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".models-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("chmod temp file: %w", err)
	}
	// Windows 的 os.Rename 不覆盖已存在文件，先移除旧文件。
	if _, err := os.Stat(path); err == nil {
		if err := os.Remove(path); err != nil {
			os.Remove(tmpName)
			return fmt.Errorf("remove old registry: %w", err)
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("rename models registry: %w", err)
	}
	return nil
}

// RegistryBackend 注册表持久化后端（2026-12-20）。
//
// 默认后端是 models.json 文件（RegistryStore 自带 mtime 热更新）；携带 PostgreSQL
// 的部署改用 store.ModelRegistryStore 实现本接口，模型与角色绑定落库。
// 接口放在 pkg/config 是为了不反向依赖 internal/store（pkg 不得 import internal）。
type RegistryBackend interface {
	// Load 返回完整快照；不存在/空注册表返回空结构，不要返回 nil。
	Load() (*ModelsRegistryFile, error)
	// Save 持久化完整快照（DB 后端应在事务内替换该 owner 的全部行）。
	Save(*ModelsRegistryFile) error
	// Reload 报告外部是否改动了持久层。DB 单进程模式无外部写者，返回 false；
	// 文件后端由 RegistryStore 自己的 mtime 逻辑处理。
	Reload() (bool, error)
}

// RegistryStore 注册表运行时持有者：内存数据 + 持久化后端（文件或数据库）。
// 并发安全：全部方法走内部 RWMutex。由 bootstrap 构造注入 ModelFactory。
type RegistryStore struct {
	mu       sync.RWMutex
	path     string
	lastMod  time.Time
	lastSize int64
	loaded   bool
	backend  RegistryBackend
	file     *ModelsRegistryFile
	bindings map[string]RoleBinding
	byID     map[string]types.ModelEntry
}

// NewRegistryStore 构造并立即加载注册表。文件不存在时得到空注册表
// （model_ref 引用会在解析期报错，绑定操作会落盘创建文件）。
func NewRegistryStore(path string) (*RegistryStore, error) {
	s := &RegistryStore{path: path}
	if _, err := s.MaybeReload(); err != nil {
		return nil, err
	}
	return s, nil
}

// NewRegistryStoreWithBackend 用数据库等外部后端构造注册表（2026-12-20）。
//
// 与 NewRegistryStore 的区别：不从文件读、不做 mtime 热更新；内存态由后端 Load
// 初始化，写操作经后端 Save 持久化。RegisterStore 仍是唯一并发入口。
func NewRegistryStoreWithBackend(backend RegistryBackend) (*RegistryStore, error) {
	if backend == nil {
		return nil, fmt.Errorf("models registry: backend is nil")
	}
	file, err := backend.Load()
	if err != nil {
		return nil, err
	}
	if file == nil {
		file = &ModelsRegistryFile{}
	}
	if err := file.Validate(); err != nil {
		return nil, fmt.Errorf("invalid models registry from backend: %w", err)
	}
	s := &RegistryStore{backend: backend, loaded: true, file: file}
	s.rebuildIndexLocked()
	return s, nil
}

// NewEmptyRegistryStore 构造一个空注册表（文件缺失/损坏时的兜底）：loaded=true、索引为空，
// 后续 Add/Bind 经 Save 原子落盘重建文件。用途是"注册表坏了也不能失去写能力"——
// 模型页可以新增模型把文件修回来（bootstrap 在读取失败时用它代替 nil）。
func NewEmptyRegistryStore(path string) *RegistryStore {
	s := &RegistryStore{path: path, loaded: true, file: &ModelsRegistryFile{}}
	s.rebuildIndexLocked()
	return s
}

// NewEmptyRegistryStoreWithBackend 同 NewEmptyRegistryStore，但为空内存态绑定外部后端，
// 后续写入落库（DB 读取失败时仍保留模型页写能力）。
func NewEmptyRegistryStoreWithBackend(backend RegistryBackend) *RegistryStore {
	s := &RegistryStore{backend: backend, loaded: true, file: &ModelsRegistryFile{}}
	s.rebuildIndexLocked()
	return s
}

// MaybeReload 检查文件 mtime/size，变化则重载并重建索引。
// 返回是否发生了重载。文件被删除视为清空（回到无注册表状态）。
func (s *RegistryStore) MaybeReload() (bool, error) {
	// 数据库后端：本进程的写操作已经同步内存，没有外部写者；无需每次调用查库。
	// 文件后端保留原有 mtime 逻辑（手改 models.json 即时生效）。
	if s.backend != nil {
		changed, err := s.backend.Reload()
		if err != nil || !changed {
			return false, err
		}
		file, err := s.backend.Load()
		if err != nil {
			return false, err
		}
		if file == nil {
			file = &ModelsRegistryFile{}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.loaded = true
		s.file = file
		s.rebuildIndexLocked()
		return true, nil
	}
	info, err := os.Stat(s.path)
	if err != nil && !os.IsNotExist(err) {
		return false, fmt.Errorf("stat models registry %s: %w", s.path, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	exists := err == nil
	if s.loaded && exists && info.ModTime().Equal(s.lastMod) && info.Size() == s.lastSize {
		return false, nil
	}
	if s.loaded && !exists {
		// 文件被删除：清空（保持 loaded 语义，避免反复 stat 重载）。
		s.lastMod, s.lastSize = time.Time{}, 0
		s.file = &ModelsRegistryFile{}
		s.rebuildIndexLocked()
		return true, nil
	}
	file, err := LoadModelsRegistry(s.path)
	if err != nil {
		// 手改坏文件时不吞错：保留旧数据继续服务，向调用方报错。
		return false, err
	}
	if file == nil {
		file = &ModelsRegistryFile{}
	}
	if exists {
		s.lastMod, s.lastSize = info.ModTime(), info.Size()
	} else {
		s.lastMod, s.lastSize = time.Time{}, 0
	}
	s.loaded = true
	s.file = file
	s.rebuildIndexLocked()
	return true, nil
}

// rebuildIndexLocked 重建 byID 索引与 bindings 副本（调用方持写锁）。
func (s *RegistryStore) rebuildIndexLocked() {
	s.byID = make(map[string]types.ModelEntry, len(s.file.Models))
	for _, e := range s.file.Models {
		s.byID[e.ID] = e
	}
	s.bindings = make(map[string]RoleBinding, len(s.file.RoleBindings))
	for k, v := range s.file.RoleBindings {
		s.bindings[k] = v
	}
}

// ModelByID 查模型条目；未命中返回 false。
func (s *RegistryStore) ModelByID(id string) (types.ModelEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.byID[id]
	return e, ok
}

// Models 返回模型条目清单副本（按 ID 排序，稳定展示序）。
func (s *RegistryStore) Models() []types.ModelEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]types.ModelEntry, 0, len(s.file.Models))
	for _, e := range s.file.Models {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Binding 查角色绑定；未命中返回 false。
func (s *RegistryStore) Binding(roleID string) (RoleBinding, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.bindings[roleID]
	return b, ok
}

// Bindings 返回全部绑定副本。
func (s *RegistryStore) Bindings() map[string]RoleBinding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]RoleBinding, len(s.bindings))
	for k, v := range s.bindings {
		out[k] = v
	}
	return out
}

// persistLocked 将内存态写回持久层（调用方持写锁）。
// 文件模式刷新 mtime 基线；数据库后端由 backend 事务写入。
func (s *RegistryStore) persistLocked() error {
	if s.backend != nil {
		if err := s.backend.Save(s.file); err != nil {
			return err
		}
		s.loaded = true
		return nil
	}
	if err := s.file.Save(s.path); err != nil {
		return err
	}
	if info, err := os.Stat(s.path); err == nil {
		s.lastMod, s.lastSize = info.ModTime(), info.Size()
	}
	s.loaded = true
	return nil
}

// SetBinding 写入/清除（modelID 为空串）角色绑定并落盘。
//
// 保留已配置的备胎链：换主模型不应清掉 fallback（2026-12-19 修复——此前 UI 每次
// 切换主模型都会重建 RoleBinding，手改的 fallback 被静默抹掉，降级链永远不生效）。
// 要显式修改/清空备胎链请用 SetBindingWithFallback。
func (s *RegistryStore) SetBinding(roleID, modelID, thinking string) error {
	return s.setBinding(roleID, modelID, thinking, nil, false)
}

// SetBindingWithFallback 写入角色绑定并**显式替换**备胎链（nil/空 = 清空）。
// 用于模型配置页保存备胎；不改变主模型的连通性语义（调用方负责是否探测）。
func (s *RegistryStore) SetBindingWithFallback(roleID, modelID, thinking string, fallback []string) error {
	return s.setBinding(roleID, modelID, thinking, fallback, true)
}

// setBinding 绑定写入的统一实现。replaceFallback=false 时沿用旧 fallback；
// true 时用传入列表替换（已做 trim/去空/去重，保持声明顺序）。
func (s *RegistryStore) setBinding(roleID, modelID, thinking string, fallback []string, replaceFallback bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		s.file = &ModelsRegistryFile{}
	}
	if s.file.RoleBindings == nil {
		s.file.RoleBindings = make(map[string]RoleBinding)
	}
	oldBinding, hadOld := s.file.RoleBindings[roleID]
	if modelID == "" {
		delete(s.file.RoleBindings, roleID)
	} else {
		existing := oldBinding
		if !replaceFallback {
			// 换主模型时保留备胎，但新主模型不能继续留在备胎链里（否则 Validate
			// 会以"备胎与主模型相同"拒绝整个绑定）。自动摘掉它，其余顺序不变。
			fallback = existing.Fallback
			kept := make([]string, 0, len(fallback))
			for _, id := range fallback {
				if id != modelID {
					kept = append(kept, id)
				}
			}
			fallback = kept
		}
		now := time.Now().UTC()
		s.file.RoleBindings[roleID] = RoleBinding{
			ModelID:   modelID,
			Thinking:  thinking,
			Fallback:  normalizeFallbackIDs(fallback),
			AppliedAt: &now,
		}
	}
	// 持久化失败必须回滚内存：否则 API 返回“保存失败”，下一次 LLM 调用却已经
	// 用了未落库的新绑定（DB 后端的事务失败尤其明显）。
	rollback := func() {
		if hadOld {
			s.file.RoleBindings[roleID] = oldBinding
		} else {
			delete(s.file.RoleBindings, roleID)
		}
	}
	if err := s.file.Validate(); err != nil {
		rollback()
		return fmt.Errorf("binding invalid, not saved: %w", err)
	}
	if err := s.persistLocked(); err != nil {
		rollback()
		return err
	}
	s.rebuildIndexLocked()
	return nil
}

// normalizeFallbackIDs 备胎条目 ID 的落盘归一：去空白、去空项、去重，保持顺序。
// 不校验条目是否存在（注册表可先于条目落盘；工厂在解析/保存时校验）。
func normalizeFallbackIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Add 新增模型条目并落盘；id 冲突报错。
func (s *RegistryStore) Add(entry types.ModelEntry) error {
	if entry.ID == "" || entry.Provider == "" || entry.Model == "" {
		return fmt.Errorf("新增模型需 id/provider/model 非空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		s.file = &ModelsRegistryFile{}
	}
	if _, ok := s.byID[entry.ID]; ok {
		return fmt.Errorf("模型 id %q 已存在", entry.ID)
	}
	s.file.Models = append(s.file.Models, entry)
	if err := s.file.Validate(); err != nil {
		// 回滚内存追加，避免坏状态。
		s.file.Models = s.file.Models[:len(s.file.Models)-1]
		return fmt.Errorf("新增模型校验失败: %w", err)
	}
	if err := s.persistLocked(); err != nil {
		s.file.Models = s.file.Models[:len(s.file.Models)-1]
		return err
	}
	s.rebuildIndexLocked()
	return nil
}

// Update 按 ID 替换模型条目并落盘；条目不存在报错。
// id 不可变（role_bindings / model_ref 以此引用，改 id 会让既有绑定悬空）；
// api_key 的"留空保留旧值"语义由调用方（ModelFactory.UpdateModel）处理，本层原样落盘。
func (s *RegistryStore) Update(entry types.ModelEntry) error {
	if entry.ID == "" || entry.Provider == "" || entry.Model == "" {
		return fmt.Errorf("更新模型需 id/provider/model 非空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		s.file = &ModelsRegistryFile{}
	}
	idx := -1
	for i, e := range s.file.Models {
		if e.ID == entry.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("模型 id %q 不存在", entry.ID)
	}
	old := s.file.Models[idx]
	s.file.Models[idx] = entry
	if err := s.file.Validate(); err != nil {
		s.file.Models[idx] = old
		return fmt.Errorf("更新模型校验失败: %w", err)
	}
	if err := s.persistLocked(); err != nil {
		s.file.Models[idx] = old
		return err
	}
	s.rebuildIndexLocked()
	return nil
}

// Delete 删除模型条目并持久化；不存在报错。
//
// 引用检查在 ModelFactory.DeleteModel 里做（角色绑定/model_ref/Bot 名册），
// 本层只负责条目本身；直接调用本方法可能留下悬空绑定，业务入口不要绕过工厂。
func (s *RegistryStore) Delete(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("模型 id 不能为空")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		s.file = &ModelsRegistryFile{}
	}
	idx := -1
	for i, e := range s.file.Models {
		if e.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("模型 id %q 不存在", id)
	}
	old := s.file.Models[idx]
	s.file.Models = append(s.file.Models[:idx], s.file.Models[idx+1:]...)
	if err := s.file.Validate(); err != nil {
		s.file.Models = append(s.file.Models, old)
		return fmt.Errorf("删除模型校验失败: %w", err)
	}
	if err := s.persistLocked(); err != nil {
		s.file.Models = append(s.file.Models, old)
		return err
	}
	s.rebuildIndexLocked()
	return nil
}
