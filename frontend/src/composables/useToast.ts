import { ref } from 'vue'

export type ToastType = 'info' | 'success' | 'error'

export interface ToastItem {
  id: number
  message: string
  type: ToastType
}

const items = ref<ToastItem[]>([])
let nextId = 1

function remove(id: number): void {
  items.value = items.value.filter((item) => item.id !== id)
}

export function toast(message: string, type: ToastType = 'info', duration = 3000): void {
  const id = nextId++
  items.value = [...items.value, { id, message, type }]
  window.setTimeout(() => remove(id), duration)
}

export function useToast() {
  return { items, toast, remove }
}
