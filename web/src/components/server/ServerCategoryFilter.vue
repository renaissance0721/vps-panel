<script setup lang="ts">
import { watch } from 'vue'
import { NButton } from 'naive-ui'
import type { ServerCategory, ServerRecord } from '../../types/server'
import { categoryColorSpec } from '../../serverCategoryColor'

const props = defineProps<{ categories: ServerCategory[]; servers: ServerRecord[]; modelValue: number | 'all' | 'uncategorized' }>()
const emit = defineEmits<{ 'update:modelValue': [value: number | 'all' | 'uncategorized'] }>()
watch(() => props.categories, categories => { if (typeof props.modelValue === 'number' && !categories.some(c => c.id === props.modelValue)) emit('update:modelValue', 'all') }, { deep: true })
</script>
<template>
  <div v-if="categories.length" class="category-filter" aria-label="服务器分类筛选">
    <n-button size="small" :type="modelValue === 'all' ? 'primary' : 'default'" @click="emit('update:modelValue', 'all')">全部 {{ servers.length }}</n-button>
    <n-button
      v-for="category in categories"
      :key="category.id"
      size="small"
      :title="category.name"
      :type="modelValue === category.id ? 'primary' : 'default'"
      :style="modelValue === category.id ? undefined : { backgroundColor: categoryColorSpec(category.id).color, borderColor: categoryColorSpec(category.id).borderColor, color: categoryColorSpec(category.id).textColor }"
      @click="emit('update:modelValue', category.id)"
    >
      {{ category.name }} {{ servers.filter(s => (s.category_ids ?? []).includes(category.id)).length }}
    </n-button>
    <n-button size="small" :type="modelValue === 'uncategorized' ? 'primary' : 'default'" @click="emit('update:modelValue', 'uncategorized')">未分类 {{ servers.filter(s => !(s.category_ids ?? []).length).length }}</n-button>
  </div>
</template>
<style scoped>.category-filter { display: flex; flex-wrap: wrap; gap: 6px; margin: 12px 0; } .category-filter :deep(.n-button) { max-width: 100%; } .category-filter :deep(.n-button__content) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }</style>
