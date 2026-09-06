<script lang="ts" setup>
/** 「工具→远程监控」入口薄壳: 转发到共用详情对话框(目标选择模式, 不固定 pane)。 */
import MonitorDetailDialog from './MonitorDetailDialog.vue'

defineProps<{show: boolean}>()
const emit = defineEmits<{'update:show': [v: boolean]}>()
</script>

<template>
  <MonitorDetailDialog :show="show" @update:show="emit('update:show', $event)"/>
</template>
