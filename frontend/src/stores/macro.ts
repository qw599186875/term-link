import {defineStore} from 'pinia'
import {ref} from 'vue'
import {model} from '../../wailsjs/go/models'

type MacroEvent = model.MacroEvent

/** 宏录制状态: TerminalView.sendInput 每次键入时调用 capture(), 记录按键与时间间隔。 */
export const useMacroStore = defineStore('macro', () => {
  const recording = ref(false)
  const events = ref<MacroEvent[]>([])
  const startedAt = ref(0)
  let lastAt = 0

  function start() {
    events.value = []
    recording.value = true
    startedAt.value = Date.now()
    lastAt = startedAt.value
  }

  function capture(text: string) {
    if (!recording.value || !text) return
    const now = Date.now()
    const delay = Math.max(0, now - lastAt)
    lastAt = now
    events.value.push({keyChar: text, delayMs: delay})
  }

  function stop(): MacroEvent[] {
    recording.value = false
    return events.value
  }

  function cancel() {
    recording.value = false
    events.value = []
  }

  return {recording, events, startedAt, start, capture, stop, cancel}
})
