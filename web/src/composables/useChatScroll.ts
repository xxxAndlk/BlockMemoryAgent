import { nextTick, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'

/** 距底部不足该值时仍视为贴底，兼容小数像素和最后一行附近的阅读位置。 */
export const CHAT_BOTTOM_THRESHOLD = 80

export interface ChatScrollAnchor {
  scrollHeight: number
  scrollTop: number
}

export function chatDistanceFromBottom(el: Pick<HTMLElement, 'scrollHeight' | 'scrollTop' | 'clientHeight'>): number {
  return Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight)
}

/** 历史消息前插后，按新增高度平移视口，让用户正在看的消息保持原位。 */
export function chatScrollTopAfterPrepend(anchor: ChatScrollAnchor, nextScrollHeight: number): number {
  return Math.max(0, anchor.scrollTop + nextScrollHeight - anchor.scrollHeight)
}

/**
 * 对话流统一滚动策略：
 * - 仅用户此前贴底时跟随新增/撑高内容；上翻阅读绝不强拉。
 * - ResizeObserver 覆盖同回合工具卡、Markdown、图片和流式正文造成的高度变化。
 * - 程序滚动与用户滚动分开识别，避免吸底动作反过来污染跟随状态。
 * - 浏览器原生 overflow-anchor 由调用方关闭，避免与这里的显式锚点恢复互相争夺视口。
 */
export function useChatScroll(
  containerRef: Ref<HTMLElement | null>,
  contentRef: Ref<HTMLElement | null>,
) {
  const stickToBottom = ref(true)
  let resizeObserver: ResizeObserver | null = null
  let followFrame: number | undefined
  let mountFrame: number | undefined
  let programmaticTimer: number | undefined
  let programmaticTop: number | null = null

  function markProgrammatic(top: number) {
    programmaticTop = top
    if (programmaticTimer !== undefined) window.clearTimeout(programmaticTimer)
    // scroll 事件通常在下一帧派发；若元素已在目标位置没有事件，也不能永久吞掉用户滚动。
    programmaticTimer = window.setTimeout(() => {
      programmaticTop = null
      programmaticTimer = undefined
    }, 120)
  }

  function onScroll() {
    const el = containerRef.value
    if (!el) return
    if (programmaticTop !== null && Math.abs(el.scrollTop - programmaticTop) < 2) return
    // 与程序目标不一致，说明用户已接管滚动。
    programmaticTop = null
    stickToBottom.value = chatDistanceFromBottom(el) < CHAT_BOTTOM_THRESHOLD
  }

  function scrollToBottom(force = true) {
    const el = containerRef.value
    if (!el || (!force && !stickToBottom.value)) return
    const top = Math.max(0, el.scrollHeight - el.clientHeight)
    stickToBottom.value = true
    markProgrammatic(top)
    el.scrollTop = top
  }

  /** 合并同一帧内的多次内容增长，避免流式 patch 反复读写布局。 */
  function followContent() {
    if (!stickToBottom.value) return
    if (followFrame !== undefined) cancelAnimationFrame(followFrame)
    followFrame = requestAnimationFrame(() => {
      followFrame = undefined
      scrollToBottom(false)
    })
  }

  function captureScrollAnchor(): ChatScrollAnchor | null {
    const el = containerRef.value
    if (!el) return null
    return { scrollHeight: el.scrollHeight, scrollTop: el.scrollTop }
  }

  function restoreScrollAnchor(anchor: ChatScrollAnchor) {
    const el = containerRef.value
    if (!el) return
    if (followFrame !== undefined) {
      cancelAnimationFrame(followFrame)
      followFrame = undefined
    }
    const top = chatScrollTopAfterPrepend(anchor, el.scrollHeight)
    markProgrammatic(top)
    el.scrollTop = top
    stickToBottom.value = chatDistanceFromBottom(el) < CHAT_BOTTOM_THRESHOLD
  }

  // 空态 ↔ 消息流会替换内容根节点，观察器必须随 ref 迁移，不能只盯住挂载时的节点。
  watch(contentRef, (el, previous) => {
    if (!resizeObserver) return
    if (previous) resizeObserver.unobserve(previous)
    if (el) resizeObserver.observe(el)
  }, { flush: 'post' })

  onMounted(() => {
    if (typeof ResizeObserver !== 'undefined') {
      resizeObserver = new ResizeObserver(followContent)
      if (contentRef.value) resizeObserver.observe(contentRef.value)
    }
    // 首次进入才强制落底；后续同会话刷新不再走挂载/清空流程。
    void nextTick(() => {
      scrollToBottom(true)
      mountFrame = requestAnimationFrame(() => scrollToBottom(true))
    })
  })

  onBeforeUnmount(() => {
    resizeObserver?.disconnect()
    if (followFrame !== undefined) cancelAnimationFrame(followFrame)
    if (mountFrame !== undefined) cancelAnimationFrame(mountFrame)
    if (programmaticTimer !== undefined) window.clearTimeout(programmaticTimer)
  })

  return {
    stickToBottom,
    onScroll,
    followContent,
    scrollToBottom,
    captureScrollAnchor,
    restoreScrollAnchor,
  }
}
