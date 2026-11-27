package tool

// gui_controller.go 浏览器/桌面操作的确定性执行控制。
//
// 这里不靠提示词劝说模型：通道路由、重复导航、真实进展、人工接管和任务级上限
// 全部在统一 Dispatch 边界执行，主 Agent、测试助手与程序化调用方使用同一套语义。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	guiStatusRunning      = "running"
	guiStatusWaitingHuman = "waiting_human"

	guiMaxActionsPerTurn = 120
	guiMaxTurnDuration   = 30 * time.Minute
)

type guiRunState struct {
	status              string
	started             time.Time
	steps               int
	lastActionSig       string
	lastToolName        string
	lastResultHash      string
	lastStateHash       string
	noProgressStreak    int
	lastNavigateURL     string
	lastNavigateHash    string
	awaitingObservation bool
	observationSurface  string
	lastChallengeHash   string
}

type guiRunController struct {
	mu     sync.Mutex
	states map[string]*guiRunState
}

func newGUIRunController() *guiRunController {
	return &guiRunController{states: make(map[string]*guiRunState)}
}

// IsGUIAutomationTool 判断工具是否操作浏览器或真实桌面。
func IsGUIAutomationTool(name string) bool {
	return strings.HasPrefix(name, "ui_preview__browser_") ||
		strings.HasPrefix(name, "host_computer_use__")
}

func guiSurface(name string) string {
	switch {
	case strings.HasPrefix(name, "ui_preview__browser_"):
		return "browser"
	case strings.HasPrefix(name, "host_computer_use__browser_"):
		return "desktop_browser"
	case strings.HasPrefix(name, "host_computer_use__"):
		return "desktop"
	default:
		return ""
	}
}

func (g *guiRunController) state(scope string) *guiRunState {
	if scope == "" {
		scope = "default"
	}
	st := g.states[scope]
	if st == nil {
		st = &guiRunState{status: guiStatusRunning, started: time.Now()}
		g.states[scope] = st
	}
	return st
}

func (g *guiRunController) reset(scope string) {
	if g == nil || scope == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.states, scope)
}

func (r *Registry) beforeGUI(ctx context.Context, name string, args map[string]any) (*Result, error) {
	if r.gui == nil || !IsGUIAutomationTool(name) {
		return nil, nil
	}
	scope := scopeKeyFromCtx(ctx)
	surface := guiSurface(name)
	roleID := RoleIDFromContext(ctx)

	// 网页工具必须走 Playwright 的 DOM/ARIA 通道。语义浏览器不可用时保留桌面
	// browser_* 作为降级，不因插件临时断开把整个电脑操作能力一并禁掉。
	if surface == "desktop_browser" && r.semanticBrowserAvailable(roleID) {
		return guiRejected(name, "网页操作必须改用 ui_preview 的语义浏览器工具。"+
			"请 tool_mount 挂载 ui_preview__browser_tabs、ui_preview__browser_snapshot、"+
			"ui_preview__browser_click 等工具，先读取当前页面再按元素 ref 点击；不要用桌面坐标或重复输入 URL 代替。"), nil
	}

	r.gui.mu.Lock()
	defer r.gui.mu.Unlock()
	st := r.gui.state(scope)
	if st.status == guiStatusWaitingHuman {
		return guiRejected(name, "页面正在等待用户人工接管，自动 GUI 动作已暂停。不得刷新、重新导航或继续点击。"), nil
	}
	if st.started.IsZero() {
		st.started = time.Now()
	}
	if st.steps >= guiMaxActionsPerTurn || time.Since(st.started) > guiMaxTurnDuration {
		msg := fmt.Sprintf("GUI 任务达到执行上限（%d 步或 %s），已停止以防失控；请缩小任务范围或由用户明确续跑", guiMaxActionsPerTurn, guiMaxTurnDuration)
		return &Result{Tool: name, Error: msg, Category: ResultCategoryExecutionFailed}, fmt.Errorf("%w: %s", ErrLoopExit, msg)
	}
	if st.awaitingObservation && !isGUIObservation(name, st.observationSurface) {
		return guiRejected(name, "人工接管后尚未确认最新界面状态。浏览器必须先 ui_preview__browser_snapshot；"+
			"桌面必须先 screenshot 或 get_ui_tree。禁止在旧坐标、旧元素 ref 上继续操作。"), nil
	}
	if BareToolName(name) == "browser_navigate" && surface == "browser" {
		url := strings.TrimSpace(stringArg(args, "url"))
		if st.lastToolName == "browser_navigate" {
			return guiRejected(name, "已拦截连续导航：上一步已经打开页面，本步不得再用另一个 URL 代替页面操作。"+
				"请先 browser_snapshot/browser_find，再按最新元素 ref 点击或填写表单。"), nil
		}
		if url != "" && st.lastNavigateURL == url && st.lastStateHash != "" && st.lastStateHash == st.lastNavigateHash {
			return guiRejected(name, "该 URL 已打开且此后没有确认的页面状态变化，重复导航已拦截。"+
				"请改用 browser_snapshot 或 browser_find 找到目标按钮，再按最新元素 ref 执行 browser_click。"+
				"确需刷新时应说明原因，不能将重新输入 URL 当作页面点击。"), nil
		}
	}
	st.steps++
	return nil, nil
}

func (r *Registry) afterGUI(ctx context.Context, name string, args map[string]any, result *Result) error {
	if r.gui == nil || !IsGUIAutomationTool(name) || result == nil {
		return nil
	}
	// 用户停止/上下文取消优先于停滞计数与验证页识别，不得把取消包装成普通
	// GUI 失败后继续推进 ReAct 循环。
	if err := ctx.Err(); err != nil {
		return err
	}
	scope := scopeKeyFromCtx(ctx)
	r.gui.mu.Lock()
	defer r.gui.mu.Unlock()
	st := r.gui.state(scope)
	stateHash := guiResultHash(result)

	if reason := guiHumanGateReason(result.Output + "\n" + result.Error); reason != "" {
		if st.lastChallengeHash == stateHash && !st.awaitingObservation {
			msg := "人工接管后页面仍处于登录/安全验证状态，已停止自动操作；请确认页面状态后再发起新任务"
			result.Success = false
			result.Error = strings.TrimSpace(result.Error + "\n" + msg)
			return fmt.Errorf("%w: %s", ErrLoopExit, msg)
		}
		st.status = guiStatusWaitingHuman
		// 等待用户期间释放控制器锁，其他会话仍可运行；本 scope 的并发动作会被
		// waiting_human 状态拒绝。会话取消由 hook 的 ctx 直接打断等待。
		r.gui.mu.Unlock()
		answer, err := r.waitForGUIHuman(ctx, reason)
		r.gui.mu.Lock()
		if err != nil {
			st.status = guiStatusRunning
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			msg := "页面需要人工接管，但提问通道不可用或已中断，自动操作已停止: " + err.Error()
			result.Success = false
			result.Error = strings.TrimSpace(result.Error + "\n" + msg)
			return fmt.Errorf("%w: %s", ErrLoopExit, msg)
		}
		st.status = guiStatusRunning
		st.lastChallengeHash = stateHash
		st.awaitingObservation = true
		st.observationSurface = guiSurface(name)
		if st.observationSurface == "desktop_browser" {
			st.observationSurface = "desktop"
		}
		st.noProgressStreak = 0
		st.lastActionSig = ""
		if strings.Contains(answer, "停止本任务") || strings.Contains(answer, "取消任务") {
			msg := "用户在人工接管时选择停止任务"
			result.Success = false
			result.Error = strings.TrimSpace(result.Error + "\n" + msg)
			return fmt.Errorf("%w: %s", ErrLoopExit, msg)
		}
		result.Output += "\n【人工接管完成】用户答复：" + answer +
			"\n下一步必须重新读取最新页面/窗口状态（浏览器 browser_snapshot，桌面 screenshot 或 get_ui_tree）；旧元素引用与坐标一律作废。"
		return nil
	}

	actionRaw, _ := json.Marshal(args)
	actionSig := name + "|" + string(actionRaw)
	sameAction := st.lastActionSig == actionSig
	sameResult := stateHash != "" && st.lastResultHash == stateHash
	explicitNoProgress := guiExplicitNoProgress(result)
	unchangedObservation := isGUIObservation(name, guiSurface(name)) && stateHash != "" && stateHash == st.lastStateHash
	if explicitNoProgress || (sameAction && sameResult) || unchangedObservation {
		st.noProgressStreak++
	} else {
		st.noProgressStreak = 0
	}
	st.lastActionSig = actionSig
	st.lastToolName = BareToolName(name)
	st.lastResultHash = stateHash
	if !explicitNoProgress && result.Success {
		st.lastStateHash = stateHash
	}

	if st.awaitingObservation && result.Success && isGUIObservation(name, st.observationSurface) {
		st.awaitingObservation = false
		st.observationSurface = ""
		st.lastChallengeHash = ""
		st.noProgressStreak = 0
	}

	if BareToolName(name) == "browser_navigate" && guiSurface(name) == "browser" && result.Success {
		st.lastNavigateURL = strings.TrimSpace(stringArg(args, "url"))
		st.lastNavigateHash = stateHash
	}

	if st.noProgressStreak == 2 {
		result.Output += "\n【GUI 停滞预警】连续动作没有确认的真实界面进展。不要重试同一动作或重新输入 URL；" +
			"先重新 snapshot/get_ui_tree，换用语义目标。若页面要求登录或安全验证，立即停止并等待用户接管。"
	}
	if st.noProgressStreak >= 3 {
		msg := "GUI 操作连续 3 次没有真实进展，已硬熔断；未执行更多重复动作"
		result.Success = false
		result.Error = strings.TrimSpace(result.Error + "\n" + msg)
		return fmt.Errorf("%w: %s", ErrLoopExit, msg)
	}
	return nil
}

func (r *Registry) semanticBrowserAvailable(roleID string) bool {
	const snapshot = "ui_preview__browser_snapshot"
	r.mu.RLock()
	_, ok := r.tools[snapshot]
	r.mu.RUnlock()
	if !ok {
		return false
	}
	if r.pluginVisibility == nil {
		return true
	}
	owned, visible := r.pluginVisibility(roleID, snapshot)
	return owned && visible
}

func (r *Registry) waitForGUIHuman(ctx context.Context, reason string) (string, error) {
	r.mu.RLock()
	ask, _ := r.tools["ask_user"].(*askUserTool)
	var hook AskUserHookFunc
	if ask != nil {
		hook = ask.hook
	}
	r.mu.RUnlock()
	if hook == nil {
		return "", errors.New("ask_user 未接线")
	}
	return hook(ctx, "页面需要人工完成登录或安全验证，是否已在当前页面处理完成？", AskUserOptions{
		Options: []AskUserOption{
			{ID: "completed", Label: "已完成，继续", Description: "保留当前页面，由 Agent 重新读取界面后继续"},
			{ID: "stop", Label: "停止本任务", Description: "不再执行任何后续 GUI 动作"},
		},
		Detail: "检测到：" + reason + "。自动操作已暂停；请不要刷新或关闭当前页面，完成验证后选择继续。",
	})
}

func guiRejected(name, message string) *Result {
	return &Result{Tool: name, Category: ResultCategoryValidationRejected, Error: message}
}

func isGUIObservation(name, surface string) bool {
	bare := BareToolName(name)
	if surface == "browser" {
		return bare == "browser_snapshot" || bare == "browser_tabs"
	}
	if surface == "desktop" || surface == "desktop_browser" {
		switch bare {
		case "screenshot", "get_ui_tree", "list_windows", "find_element":
			return true
		}
	}
	return false
}

func guiResultHash(result *Result) string {
	raw := fmt.Sprintf("%t\n%s\n%s", result.Success, result.Output, result.Error)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func guiExplicitNoProgress(result *Result) bool {
	if !result.Success || result.Error != "" {
		return true
	}
	text := strings.ToLower(result.Output)
	for _, marker := range []string{"no_visible_change", "no visible change", "unverified", "not verified", "未观察到可见变化", "未验证"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func guiHumanGateReason(text string) string {
	lower := strings.ToLower(text)
	patterns := []struct {
		marker string
		reason string
	}{
		{"verify you are human", "页面要求真人验证"},
		{"captcha", "页面出现 CAPTCHA"},
		{"turnstile", "页面出现 Turnstile 验证"},
		{"checking your browser", "Cloudflare 正在检查浏览器"},
		{"cf-chl", "页面出现 Cloudflare 挑战"},
		{"attention required! | cloudflare", "Cloudflare 拒绝了自动访问"},
		{"人机验证", "页面要求人机验证"},
		{"安全验证", "页面要求安全验证"},
		{"滑动验证", "页面要求滑动验证"},
		{"滑块验证", "页面要求滑块验证"},
		{"登录后继续", "页面要求登录后继续"},
		{"请先登录", "页面要求先登录"},
		{"需要登录", "页面需要登录"},
		{"log in to continue", "页面要求登录后继续"},
		{"sign in to continue", "页面要求登录后继续"},
		{"401 unauthorized", "页面返回未授权"},
		{"access denied", "页面拒绝访问"},
	}
	for _, p := range patterns {
		if strings.Contains(lower, strings.ToLower(p.marker)) {
			return p.reason
		}
	}
	return ""
}
