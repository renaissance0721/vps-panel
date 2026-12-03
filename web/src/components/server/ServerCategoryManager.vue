<script setup lang="ts">
import { ref } from 'vue'
import { NButton, NCard, NInput, NModal, NPopconfirm } from 'naive-ui'
import type { ServerCategory, ServerRecord } from '../../types/server'
import { createServerCategory, renameServerCategory, deleteServerCategory } from '../../api/serverCategories'
const props = defineProps<{ show: boolean; categories: ServerCategory[]; servers: ServerRecord[] }>()
const emit = defineEmits<{ 'update:show': [value: boolean]; changed: [] }>()
const name = ref(''); const editing = ref<number | null>(null); const editName = ref(''); const error = ref(''); const busy = ref(false)
async function run(action: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await action(); emit('changed') } catch (e) { error.value = e instanceof Error ? e.message : '操作失败' } finally { busy.value = false }
}
async function add() { await run(async () => { await createServerCategory(name.value); name.value = '' }) }
async function rename(id: number) { await run(async () => { await renameServerCategory(id, editName.value); editing.value = null }) }
</script>
<template>
  <n-modal :show="show" @update:show="emit('update:show', $event)">
    <n-card title="分类管理" closable :bordered="false" class="category-manager" @close="emit('update:show', false)">
      <form class="category-row" @submit.prevent="add"><n-input v-model:value="name" maxlength="40" placeholder="分类名称" /><n-button attr-type="submit" type="primary" :loading="busy">新增</n-button></form>
      <p v-if="error" role="alert" class="category-error">{{ error }}</p>
      <div v-for="category in categories" :key="category.id" class="category-row">
        <n-input v-if="editing === category.id" v-model:value="editName" maxlength="40" @keyup.enter="rename(category.id)" />
        <span v-else class="category-name">{{ category.name }}（{{ servers.filter(s => s.category_ids.includes(category.id)).length }}）</span>
        <n-button v-if="editing === category.id" size="small" :disabled="busy" @click="rename(category.id)">保存</n-button>
        <n-button v-else size="small" :disabled="busy" @click="editing = category.id; editName = category.name">重命名</n-button>
        <n-button v-if="editing === category.id" size="small" @click="editing = null">取消</n-button>
        <n-popconfirm v-else @positive-click="run(() => deleteServerCategory(category.id))"><template #trigger><n-button size="small" type="error" :disabled="busy">删除</n-button></template>删除分类不会影响服务器，确定删除？</n-popconfirm>
      </div>
    </n-card>
  </n-modal>
</template>
<style scoped>.category-manager { width: min(560px, 95vw); } .category-row { display:flex; align-items:center; gap:8px; margin:8px 0; } .category-name { flex:1; overflow-wrap:anywhere; } .category-error { color: var(--color-error, #c33); }</style>
