<script lang="ts" setup>
import {onBeforeUnmount, ref} from 'vue'
import type {Component} from 'vue'

export interface MenuItem {
  label?: string
  icon?: Component
  /** 右侧快捷键提示(仅展示, 不注册按键)。 */
  shortcut?: string
  danger?: boolean
  disabled?: boolean
  divider?: boolean
  onClick?: () => void
}

const visible = ref(false)
const x = ref(0)
const y = ref(0)
const items = ref<MenuItem[]>([])
const menuEl = ref<HTMLDivElement | null>(null)

function close() {
  visible.value = false
}

function show(ev: MouseEvent, list: MenuItem[]) {
  items.value = list
  x.value = ev.clientX
  y.value = ev.clientY
  visible.value = true
  // 确保不出视口(首次渲染后微调)
  requestAnimationFrame(() => {
    const el = menuEl.value
    if (!el) return
    const {innerWidth: w, innerHeight: h} = window
    const r = el.getBoundingClientRect()
    if (r.right > w - 8) x.value = Math.max(8, x.value - r.width)
    if (r.bottom > h - 8) y.value = Math.max(8, y.value - r.height)
  })
}

function onGlobalDown(ev: MouseEvent) {
  const el = menuEl.value
  if (el && !el.contains(ev.target as Node)) close()
}

function onKey(ev: KeyboardEvent) {
  if (ev.key === 'Escape') close()
}

onBeforeUnmount(() => {
  window.removeEventListener('mousedown', onGlobalDown)
  window.removeEventListener('keydown', onKey)
})
window.addEventListener('mousedown', onGlobalDown)
window.addEventListener('keydown', onKey)

defineExpose({show, close})
</script>

<template>
  <Teleport to="body">
    <Transition name="tl-pop">
      <div
        v-if="visible"
        ref="menuEl"
        class="fixed z-[3000] min-w-[160px] rounded-lg border border-line bg-raised p-1 shadow-2xl shadow-black/50"
        :style="{left: `${x}px`, top: `${y}px`}"
        @mousedown.prevent.stop
        @contextmenu.prevent
      >
        <template v-for="(it, i) in items" :key="i">
          <div v-if="it.divider" class="my-1 border-t border-line"/>
          <button
            v-else
            class="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-xs transition-colors"
            :class="[
              it.disabled
                ? 'cursor-not-allowed text-text-dim'
                : it.danger
                  ? 'text-danger hover:bg-danger/10'
                  : 'text-text-main hover:bg-primary/10 hover:text-primary'
            ]"
            :disabled="it.disabled"
            @click="close(); it.onClick?.()"
          >
            <component v-if="it.icon" :is="it.icon" :size="13"/>
            <span class="min-w-0 flex-1 tl-ellipsis">{{ it.label }}</span>
            <span
              v-if="it.shortcut"
              class="shrink-0 pl-4 text-[11px] text-text-dim"
            >{{ it.shortcut }}</span>
          </button>
        </template>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.tl-pop-enter-active,
.tl-pop-leave-active {
  transition: opacity 0.1s ease, transform 0.1s ease;
}
.tl-pop-enter-from,
.tl-pop-leave-to {
  opacity: 0;
  transform: scale(0.97);
}
</style>
