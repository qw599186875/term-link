import type {Component, Ref} from 'vue'

interface PromptDialogInstance {
  open(opts: {title: string; message?: string; defaultValue?: string; placeholder?: string}): Promise<string | null>
}

const singleton = {current: null as PromptDialogInstance | null}

export function registerPromptDialog(instance: PromptDialogInstance) {
  singleton.current = instance
}

export function promptForInput(opts: {title: string; message?: string; defaultValue?: string; placeholder?: string}): Promise<string | null> {
  if (!singleton.current) return Promise.resolve(window.prompt(opts.message || opts.title, opts.defaultValue || '') || null)
  return singleton.current.open(opts)
}