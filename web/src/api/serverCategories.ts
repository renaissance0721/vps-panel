import { api } from './client'
import type { ServerCategory } from '../types/server'

export const listServerCategories = () => api<{ categories: ServerCategory[] }>('/api/server-categories')
export const createServerCategory = (name: string) => api<{ category: ServerCategory }>('/api/server-categories', { method: 'POST', body: JSON.stringify({ name }) })
export const renameServerCategory = (id: number, name: string) => api<{ category: ServerCategory }>(`/api/server-categories/${id}`, { method: 'PATCH', body: JSON.stringify({ name }) })
export const deleteServerCategory = (id: number) => api<void>(`/api/server-categories/${id}`, { method: 'DELETE' })
export const reorderServerCategories = (categoryIDs: number[]) => api<{ categories: ServerCategory[] }>('/api/server-categories/order', { method: 'PUT', body: JSON.stringify({ category_ids: categoryIDs }) })
