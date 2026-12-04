export type StatusTagType = 'primary' | 'success' | 'danger' | 'info' | 'warning'

export function statusDotClass(status: string): string {
  // 走语义 token（.wb-dot-*），不写死 Tailwind 色值：深色主题下自动跟随。
  switch (status) {
    case 'running':
      return 'wb-dot wb-dot-running animate-pulse'
    case 'completed':
      return 'wb-dot wb-dot-success'
    case 'error':
      return 'wb-dot wb-dot-danger'
    case 'awaiting_clarify':
      return 'wb-dot wb-dot-warning animate-pulse'
    case 'awaiting_child':
      // 挂起等子：与 running 同色但静态不闪——会话挂起而非活跃执行
      return 'wb-dot wb-dot-primary'
    default:
      return 'wb-dot'
  }
}

export function statusText(status: string): string {
  const map: Record<string, string> = {
    running: '运行中',
    completed: '完成',
    error: '失败',
    awaiting_clarify: '待澄清',
    awaiting_child: '挂起等子',
  }
  return map[status] || status
}

export function statusTagType(status: string): StatusTagType {
  switch (status) {
    case 'running':
      return 'primary'
    case 'awaiting_child':
      return 'primary'
    case 'completed':
      return 'success'
    case 'error':
      return 'danger'
    default:
      return 'info'
  }
}

export function healthDotClass(service?: { online?: boolean }): string {
  return service?.online ? 'wb-dot wb-dot-success' : 'wb-dot wb-dot-danger'
}

export function healthStatusText(service?: { online?: boolean; detail?: string }): string {
  return service?.online ? service.detail || 'Connected' : service?.detail || 'Offline'
}
