/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{vue,js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: {
        primary: 'rgb(var(--tl-primary-rgb) / <alpha-value>)',
        accent: 'rgb(var(--tl-accent-rgb) / <alpha-value>)',
        violet: 'rgb(var(--tl-violet-rgb) / <alpha-value>)',
        success: 'rgb(var(--tl-success-rgb) / <alpha-value>)',
        warn: 'rgb(var(--tl-warn-rgb) / <alpha-value>)',
        danger: 'rgb(var(--tl-danger-rgb) / <alpha-value>)',
        info: 'rgb(var(--tl-info-rgb) / <alpha-value>)',
        canvas: 'rgb(var(--tl-bg-rgb) / <alpha-value>)',
        panel: 'rgb(var(--tl-panel-rgb) / <alpha-value>)',
        raised: 'rgb(var(--tl-raised-rgb) / <alpha-value>)',
        line: 'rgb(var(--tl-line-rgb) / <alpha-value>)',
        'text-main': 'rgb(var(--tl-text-main-rgb) / <alpha-value>)',
        'text-2': 'rgb(var(--tl-text-2-rgb) / <alpha-value>)',
        'text-sub': 'rgb(var(--tl-text-sub-rgb) / <alpha-value>)',
        'text-dim': 'rgb(var(--tl-text-dim-rgb) / <alpha-value>)',
        overlay: 'rgb(var(--tl-overlay-rgb) / <alpha-value>)',
        'term-bg': 'rgb(var(--tl-term-bg-rgb) / <alpha-value>)',
        'term-panel': 'rgb(var(--tl-term-panel-rgb) / <alpha-value>)',
        'term-border': 'rgb(var(--tl-term-border-rgb) / <alpha-value>)',
        'term-text': 'rgb(var(--tl-term-text-rgb) / <alpha-value>)',
        'term-dim': 'rgb(var(--tl-term-dim-rgb) / <alpha-value>)',
        'term-accent': 'rgb(var(--tl-term-accent-rgb) / <alpha-value>)'
      },
      fontSize: {
        '2xs': ['11px', '16px'],
        xs: ['12px', '18px'],
        sm: ['13px', '20px']
      }
    }
  },
  plugins: []
}
