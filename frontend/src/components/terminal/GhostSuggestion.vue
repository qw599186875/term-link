<script lang="ts" setup>
/**
 * 终端行尾内联建议(幽灵文本)。
 * Teleport 到 body 并绝对定位在光标之后; 不可交互、不参与布局, 只使用终端主题变量,
 * 与候选层一样不跟随应用皮肤。
 */
defineProps<{
  /** 建议后缀文本(空串不渲染)。 */
  text: string
  /** 光标后的视口坐标。 */
  x: number
  y: number
  /** 单元格高度(px), 用作行高。 */
  height: number
}>()

/** 与 TerminalView 中 xterm 的字体保持一致, 保证字符宽度对齐。 */
const FONT_FAMILY = "'Cascadia Mono','Consolas','Courier New',monospace"
</script>

<template>
  <Teleport to="body">
    <div
      v-if="text"
      class="pointer-events-none fixed z-[80] select-none whitespace-pre text-term-dim opacity-80"
      :style="{
        left: `${x}px`,
        top: `${y}px`,
        height: `${height}px`,
        lineHeight: `${height}px`,
        fontFamily: FONT_FAMILY,
        fontSize: '13px'
      }"
    >{{ text }}</div>
  </Teleport>
</template>
