<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { NButton, NCard, NInput, NModal, NPopconfirm, NTag } from 'naive-ui'
import type { ServerCategory, ServerRecord } from '../../types/server'
import {
  createServerCategory,
  renameServerCategory,
  deleteServerCategory,
  reorderServerCategories,
} from '../../api/serverCategories'
import { beginDragPreview, endDragPreview } from '../../drag'
import { moveRow } from '../../reorder'
import { categoryTagColor } from '../../serverCategoryColor'

const props = defineProps<{ show: boolean; categories: ServerCategory[]; servers: ServerRecord[] }>()
const emit = defineEmits<{ 'update:show': [value: boolean]; changed: [] }>()

const name = ref('')
const editing = ref<number | null>(null)
const editName = ref('')
const error = ref('')
const busy = ref(false)
const orderedCategories = ref<ServerCategory[]>([...props.categories])
const draggedID = ref<number | null>(null)
const dropTargetID = ref<number | null>(null)

watch(() => props.categories, (value) => {
  if (draggedID.value === null) {
    orderedCategories.value = [...value]
  }
}, { deep: true })

async function run(action: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    await action()
    emit('changed')
  } catch (e) {
    error.value = e instanceof Error ? e.message : '操作失败'
  } finally {
    busy.value = false
  }
}

async function add() {
  await run(async () => {
    await createServerCategory(name.value)
    name.value = ''
  })
}

async function rename(id: number) {
  await run(async () => {
    await renameServerCategory(id, editName.value)
    editing.value = null
  })
}

function startDrag(event: DragEvent, id: number) {
  if (busy.value || editing.value !== null || !event.dataTransfer) return
  const source = (event.currentTarget as HTMLElement | null)?.closest('.category-item') as HTMLElement | null
  if (!source || !beginDragPreview(event, source, String(id))) return
  draggedID.value = id
}

function endDrag() {
  endDragPreview()
  draggedID.value = null
  dropTargetID.value = null
}

function dragOver(event: DragEvent, id: number) {
  if (draggedID.value === null || draggedID.value === id) return
  event.preventDefault()
  dropTargetID.value = id
}

async function dropCategory(targetID: number) {
  const sourceID = draggedID.value
  endDrag()
  if (sourceID === null || sourceID === targetID || busy.value) return
  const previous = [...orderedCategories.value]
  const next = [...previous]
  if (!moveRow(next, sourceID, targetID)) return
  orderedCategories.value = next
  busy.value = true
  error.value = ''
  try {
    const response = await reorderServerCategories(next.map(item => item.id))
    orderedCategories.value = response.categories
    emit('changed')
  } catch (e) {
    orderedCategories.value = previous
    error.value = e instanceof Error ? e.message : '保存排序失败'
  } finally {
    busy.value = false
  }
}

onUnmounted(() => {
  if (draggedID.value !== null) endDrag()
})
</script>

<template>
  <n-modal :show="show" @update:show="emit('update:show', $event)">
    <n-card title="分类管理" closable :bordered="false" class="category-manager" @close="emit('update:show', false)">
      <form class="category-row" @submit.prevent="add">
        <n-input v-model:value="name" maxlength="40" placeholder="分类名称" />
        <n-button attr-type="submit" type="primary" :loading="busy">新增</n-button>
      </form>
      <p v-if="error" role="alert" class="category-error">{{ error }}</p>
      <div
        v-for="category in orderedCategories"
        :key="category.id"
        class="category-row category-item"
        :class="{ 'row-dragging': draggedID === category.id, 'row-drop-target': dropTargetID === category.id }"
        @dragover="dragOver($event, category.id)"
        @dragleave="dropTargetID === category.id && (dropTargetID = null)"
        @drop.prevent="dropCategory(category.id)"
      >
        <span
          class="drag-handle"
          :class="{ 'drag-handle--disabled': busy || editing !== null }"
          :draggable="!busy && editing === null"
          title="拖动排序"
          aria-label="拖动分类排序"
          @dragstart="startDrag($event, category.id)"
          @dragend="endDrag"
        ><span></span><span></span><span></span></span>
        <n-input v-if="editing === category.id" v-model:value="editName" maxlength="40" @keyup.enter="rename(category.id)" />
        <div v-else class="category-name">
          <n-tag size="small" :color="categoryTagColor(category.id)">{{ category.name }}</n-tag>
          <span class="secondary-text">（{{ servers.filter(s => (s.category_ids ?? []).includes(category.id)).length }}）</span>
        </div>
        <n-button v-if="editing === category.id" size="small" :disabled="busy" @click="rename(category.id)">保存</n-button>
        <n-button v-else size="small" :disabled="busy" @click="editing = category.id; editName = category.name">重命名</n-button>
        <n-button v-if="editing === category.id" size="small" @click="editing = null">取消</n-button>
        <n-popconfirm v-else @positive-click="run(() => deleteServerCategory(category.id))">
          <template #trigger>
            <n-button size="small" type="error" :disabled="busy">删除</n-button>
          </template>
          删除分类不会影响服务器，确定删除？
        </n-popconfirm>
      </div>
    </n-card>
  </n-modal>
</template>

<style scoped>
.category-manager {
  width: min(560px, 95vw);
}

.category-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 8px 0;
}

.category-item {
  padding: 6px 8px;
  border-radius: var(--radius-control, 8px);
  transition: background-color 0.15s ease;
}

.category-item.row-drop-target {
  background: var(--color-primary-soft, rgba(32, 128, 240, 0.08));
  box-shadow: inset 0 2px 0 var(--color-primary, #2080f0);
}

.category-name {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}

.category-error {
  color: var(--color-error, #c33);
}
</style>
