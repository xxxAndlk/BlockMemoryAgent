/** @type {import('tailwindcss').Config} */
export default {
  darkMode: 'class',
  content: [
    "./index.html",
    "./src/**/*.{vue,js,ts,jsx,tsx}",
  ],
  theme: {
    extend: {
      colors: {
        // ===== 语义 token（跟随 CSS 变量，自动双主题）=====
        primary: 'var(--bma-primary)',
        'primary-hover': 'var(--bma-primary-hover)',
        'primary-soft': 'var(--bma-primary-soft)',
        'primary-soft-hover': 'var(--bma-primary-soft-hover)',
        // 主色上的文字：随主题切换（深色青底配深字，浅色蓝紫底配白字）。
        // 写死 white 会在深色下变成青底白字——对比度不足且发灰。
        'on-primary': 'var(--bma-on-primary)',

        page: 'var(--bma-page)',
        card: 'var(--bma-card)',
        sunken: 'var(--bma-sunken)',
        line: 'var(--bma-border)',
        'line-strong': 'var(--bma-border-strong)',

        ink: 'var(--bma-text)',
        'ink-2': 'var(--bma-text-2)',
        'ink-3': 'var(--bma-text-3)',

        hover: 'var(--bma-hover)',
        active: 'var(--bma-active)',

        success: 'var(--bma-success)',
        'success-soft': 'var(--bma-success-soft)',
        danger: 'var(--bma-danger)',
        'danger-soft': 'var(--bma-danger-soft)',
        warning: 'var(--bma-warning)',
        'warning-soft': 'var(--bma-warning-soft)',
        info: 'var(--bma-info)',
        'info-soft': 'var(--bma-info-soft)',
        muted: 'var(--bma-muted)',
        'muted-soft': 'var(--bma-muted-soft)',

        // ===== 旧色名别名：重构过渡期保持可编译，全部映射到新变量 =====
        'dark-bg': 'var(--bma-page)',
        'dark-panel': 'var(--bma-card)',
        'dark-border': 'var(--bma-border)',
      },
      borderRadius: {
        sm: 'var(--bma-radius-sm)',
        DEFAULT: 'var(--bma-radius)',
        card: 'var(--bma-radius)',
        lg: 'var(--bma-radius-lg)',
      },
      boxShadow: {
        card: 'var(--bma-card-shadow)',
        sm: 'var(--bma-shadow-sm)',
        pop: 'var(--bma-shadow-pop)',
      },
      fontFamily: {
        sans: ['var(--bma-font)'],
        mono: ['var(--bma-font-mono)'],
      },
      fontSize: {
        // 工作台字号体系：11 / 12 / 13 / 14 / 16 / 20
        '2xs': ['11px', { lineHeight: '16px' }],
        xs: ['12px', { lineHeight: '18px' }],
        sm: ['13px', { lineHeight: '20px' }],
        base: ['14px', { lineHeight: '22px' }],
        lg: ['16px', { lineHeight: '24px' }],
        xl: ['20px', { lineHeight: '28px' }],
      },
      spacing: {
        sidebar: 'var(--bma-sidebar-w)',
        bar: 'var(--bma-bar-h)',
        header: 'var(--bma-header-h)',
        row: 'var(--bma-row-h)',
      },
    },
  },
  plugins: [],
}
