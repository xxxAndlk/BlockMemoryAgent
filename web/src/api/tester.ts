import { fetchJson } from './client'

/**
 * 测试助手（验收）的工作目录级配置，与后端 GET/PUT /api/project/tester-config 对齐。
 * mode：off=任何情况不执行；auto=按 auto_prompt 由模型判断命中才执行；on=每次完成后都验收。
 * max_rounds：最大复验轮次（1-5，默认 2）。
 *
 * 2026-11-24 WP0：GET/PUT 同时回传实际生效的 work_dir / config_path / config_hash /
 * acceptance_cancelled——“界面已关闭”必须有持久化与运行态双重核验（不能只看 PUT 200）。
 */
export interface TesterConfig {
  mode: 'off' | 'auto' | 'on'
  auto_prompt: string
  max_rounds: number
  /** 实际生效的工作目录与配置文件路径（后端回传）。 */
  work_dir?: string
  config_path?: string
  /** 配置文件内容 hash（前 12 位；缺文件时为空） */
  config_hash?: string
  exists?: boolean
  /** 该工作目录内活跃验收数（off 保存后应变为 0）。 */
  active_acceptance?: number
}

/** PUT 保存结果（后端核验后的持久化事实）。 */
export interface TesterSaveResult {
  ok: boolean
  mode: 'off' | 'auto' | 'on'
  auto_prompt?: string
  max_rounds?: number
  work_dir?: string
  config_path?: string
  config_hash?: string
  /** 本次被取消的活跃验收数（off 即时生效的证据）。 */
  acceptance_cancelled?: number
  active_acceptance?: number
  error?: string
}

export function getTesterConfig(workDir?: string): Promise<TesterConfig> {
  // 可选 workDir：按会话目录解析（不传=server 进程目录），与 project preferences 同约定
  const q = workDir ? `?work_dir=${encodeURIComponent(workDir)}` : ''
  return fetchJson(`/project/tester-config${q}`)
}

export function saveTesterConfig(config: TesterConfig, workDir?: string): Promise<TesterSaveResult> {
  return fetchJson('/project/tester-config', {
    method: 'PUT',
    body: JSON.stringify({ ...config, work_dir: workDir || undefined }),
  })
}
