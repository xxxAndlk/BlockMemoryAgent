// group_name.go 群名生成（2026-12-04）：群聊按"这个群在做什么"取名，由轻量模型**读懂语义**后产出。
//
// 为什么不用截字：群里第一句往往是"帮我看看这个群能不能正常聊天，只回复收到两个字就行"，
// 截出来的「这个群能不能正常聊天工作群」既不是项目也不是动作，用户还是不知道这群在做什么。
// 让模型读一遍、概括成「对象 + 动作」的四到十二字（如「登录接口加限流」「首页白屏排查」），
// 再统一加「工作群」后缀。
//
// 与 session_title.go 同构：异步、best-effort、模型不可用或产出为空时**不改名**——保留
// 现名或占位名（不拿截断结果粘上去凑数）。只在占位名（空 / 「未命名工作群」）时自动生效，
// 用户手起的名字不被覆盖。
package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/store"
	"github.com/blockmemory/agent/backend/pkg/textutil"
)

const (
	// groupNameMaxRunes 群名主体（不含「工作群」后缀）的上限。
	groupNameMaxRunes = 12
	// groupNameSeedRunes 送进模型的种子文本上限（只需要大意）。
	groupNameSeedRunes = 600
	// groupNameTimeout 单次命名预算（轻量调用含重试）。
	groupNameTimeout = 90 * time.Second
	// groupNameSuffix 群名统一后缀（用户要求的「××工作群」形态）。
	groupNameSuffix = "工作群"
	// groupNamePlaceholder 建群留空时落的占位名：只有它（或空串）会被自动命名覆盖。
	groupNamePlaceholder = "未命名工作群"
)

// groupNamePrompt 命名提示词。刻意钉死输出形态：一行、无标点、无后缀、无解释——
// 轻量模型爱解释，清洗只能救一部分，不如在提示里写死。
func groupNamePrompt(seed string) string {
	return "你在给一个" + groupNameSuffix + "起名。这个群里用户说一句需求，总管把它拆成工单派给执行者。" +
		"读下面的需求，理解它真正要做的事，用四到十二个字概括成「对象 + 动作」的短名。\n" +
		"要求：\n" +
		"- 具体，能看出在做什么（例：登录接口加限流、首页白屏排查、PDF 页数统计脚本）；\n" +
		"- 不要泛称（工作群、开发群、日常任务都不是名字）；\n" +
		"- 不要照抄原句、不要截成半句、不要保留「帮我/请/看一下/能不能」这类话；\n" +
		"- 不要加「" + groupNameSuffix + "」后缀，不要引号书名号，不要结尾标点，不要前缀与解释，只输出一行名字。\n\n" +
		"需求：" + textutil.TruncateRunes(seed, groupNameSeedRunes, "…")
}

// cleanGroupName 清洗模型输出：取首行、剥前缀与引号、去尾部标点、限额后补「工作群」后缀。
// 模型不守约定（给解释、给多行）时尽量抢救，救不回来返回空串（调用方据此不改名）。
func cleanGroupName(resp string) string {
	line := strings.TrimSpace(resp)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	for _, prefix := range []string{"群名：", "群名:", "群名称：", "群名称:", "名称：", "名称:", "名字：", "名字:", "标题：", "标题:"} {
		if strings.HasPrefix(line, prefix) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			break
		}
	}
	// 引号与结尾标点会交替出现（「名字」。）：反复剥到不再变化为止。
	for i := 0; i < 5; i++ {
		before := line
		line = strings.Trim(line, " \t\"'“”‘’《》<>`*_#「」")
		line = strings.TrimRight(line, "。．.!！?？;；:：,，、 ")
		if line == before {
			break
		}
	}
	// 群名里的空格没有意义（中文名字里夹空格只是模型习惯）。
	line = strings.Join(strings.Fields(line), "")
	// 占位名（还没起名）不是名字：原样返回空，避免「未命名工作群」被当成有效名字再存回去。
	if line == "" || line == groupNamePlaceholder {
		return ""
	}
	// 模型自作主张带了后缀就去掉，下面统一加一次。
	line = strings.TrimSpace(strings.TrimSuffix(line, groupNameSuffix))
	line = strings.TrimSpace(line)
	if line == "" || line == groupNamePlaceholder {
		return ""
	}
	return textutil.TruncateRunes(line, groupNameMaxRunes, "") + groupNameSuffix
}

// nameGroupWithModel 用轻量模型给群起名并返回（空串 = 起不出来，调用方保留原名）。
// 纯计算，不落库：自动路径与手动"重新取名"共用，落库时机由调用方决定。
func (s *ReactService) nameGroupWithModel(ctx context.Context, seed string) string {
	if s.modelFactory == nil || strings.TrimSpace(seed) == "" {
		return ""
	}
	callCtx, cancel := context.WithTimeout(ctx, groupNameTimeout)
	defer cancel()
	resp, err := s.modelFactory.CallLightweightWithRetry(callCtx, groupNamePrompt(seed))
	if err != nil {
		return ""
	}
	return cleanGroupName(resp)
}

// generateGroupName 建会话后的自动命名（CreateSession 以 goroutine 调用）：
// 只在群名还是占位名时生效，把「未命名工作群」换成模型起的名字。
func (s *ReactService) generateGroupName(groupID, seed string) {
	if s.store == nil || s.store.pgStore == nil || strings.TrimSpace(groupID) == "" {
		return
	}
	db := s.store.pgStore.DB()
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), groupNameTimeout+5*time.Second)
	defer cancel()
	g, ok, err := store.GetBotGroupByID(ctx, db, groupID)
	if err != nil || !ok {
		return
	}
	if name := strings.TrimSpace(g.Name); name != "" && name != groupNamePlaceholder {
		return // 用户自己起的名字不动
	}
	named := s.nameGroupWithModel(ctx, seed)
	if named == "" {
		return
	}
	if err := store.RenameBotGroupByID(ctx, db, groupID, named); err != nil {
		s.store.logError(ctx, fmt.Sprintf("[group %s] 保存群名失败", groupID), err)
	}
}

// AutoNameGroup 手动"重新取名"（POST /api/groups/:id/auto-name 用）：同步返回新名并落库。
// seed 为空时回落到本群最近一条会话的 goal；都取不到就报错让调用方提示用户。
func (s *ReactService) AutoNameGroup(ctx context.Context, groupID, seed string) (string, error) {
	if s.store == nil || s.store.pgStore == nil {
		return "", fmt.Errorf("存储未就绪")
	}
	db := s.store.pgStore.DB()
	if db == nil {
		return "", fmt.Errorf("数据库未就绪")
	}
	if strings.TrimSpace(seed) == "" {
		if s.store.pgStore.Session != nil {
			if goal, err := s.store.pgStore.Session.SessionGoalByGroup(ctx, groupID); err == nil {
				seed = goal
			}
		}
	}
	if strings.TrimSpace(seed) == "" {
		return "", fmt.Errorf("这个群还没有可据以取名的内容（先在群里说一句要做什么）")
	}
	named := s.nameGroupWithModel(ctx, seed)
	if named == "" {
		return "", fmt.Errorf("模型没能给出可用的群名，请稍后再试或手动改名")
	}
	if err := store.RenameBotGroupByID(ctx, db, groupID, named); err != nil {
		return "", err
	}
	return named, nil
}
