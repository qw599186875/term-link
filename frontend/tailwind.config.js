/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{vue,js,ts,jsx,tsx}'],
  theme: {
    extend: {
      colors: {
        primary: '#3D8BFF',
        accent: '#2DD4BF',
        violet: '#7C5CFF',
        success: '#34D399',
        warn: '#FBBF24',
        danger: '#F87171',
        info: '#60A5FA',
        canvas: '#0B0F14',
        panel: '#121822',
        raised: '#1A2230',
        line: '#232D3F',
        'text-main': '#E5EAF3',
        'text-sub': '#8B95A7',
        'text-dim': '#5B6472'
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
