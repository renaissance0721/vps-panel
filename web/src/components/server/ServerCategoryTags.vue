<script setup lang="ts">
import { computed } from 'vue'
import { NPopover, NTag } from 'naive-ui'
import type { ServerCategory } from '../../types/server'

const props = withDefaults(defineProps<{
  ids?: number[]
  categories?: ServerCategory[]
  limit?: number
  grid?: boolean
  emptyText?: string
}>(), {
  ids: () => [],
  categories: () => [],
  limit: 2,
  grid: false,
  emptyText: '',
})

const names = computed(() => props.categories.filter(c => props.ids.includes(c.id)).map(c => c.name))
const hasOverflow = computed(() => names.value.length > props.limit)
const visibleNames = computed(() => (
  hasOverflow.value ? names.value.slice(0, Math.max(1, props.limit - 1)) : names.value
))
const overflowCount = computed(() => Math.max(0, names.value.length - visibleNames.value.length))
</script>

<template>
  <span
    v-if="names.length"
    class="category-tags"
    :class="{ 'category-tags--grid': grid }"
    :style="grid ? { '--category-tag-columns': String(Math.max(1, limit)) } : undefined"
    :title="names.join('、')"
  >
    <n-tag
      v-for="name in visibleNames"
      :key="name"
      size="small"
      class="category-tag-item"
      :title="name"
    >
      {{ name }}
    </n-tag>
    <n-popover
      v-if="hasOverflow"
      trigger="click"
      placement="bottom-start"
      :show-arrow="false"
    >
      <template #trigger>
        <button
          type="button"
          class="category-tags-more"
          :aria-label="`展开全部 ${names.length} 个标签`"
          @click.stop
        >
          <span>+{{ overflowCount }}</span>
          <span class="category-tags-caret" aria-hidden="true">▾</span>
        </button>
      </template>
      <div class="category-tags-popover" @click.stop>
        <div class="category-tags-popover-title">全部标签（{{ names.length }}）</div>
        <div class="category-tags-popover-list">
          <n-tag v-for="name in names" :key="name" size="small">{{ name }}</n-tag>
        </div>
      </div>
    </n-popover>
  </span>
  <span v-else-if="emptyText" class="secondary-text category-tags-empty">{{ emptyText }}</span>
</template>

<style scoped>
.category-tags {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
}

.category-tags :deep(.n-tag) {
  max-width: 130px;
  overflow: hidden;
}

.category-tags--grid {
  display: flex;
  flex-wrap: nowrap;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  height: 24px;
}

.category-tags--grid :deep(.n-tag) {
  flex: 0 0 calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  width: calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  max-width: calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  min-width: 0;
  height: 24px;
  padding: 0 6px;
  justify-content: center;
  box-sizing: border-box;
}

.category-tags--grid :deep(.n-tag__content) {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 100%;
  text-align: center;
}

.category-tags-more {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 2px;
  height: 24px;
  padding: 0 6px;
  border: 1px solid rgba(15, 23, 42, 0.12);
  border-radius: var(--n-border-radius, 3px);
  background: rgba(15, 23, 42, 0.04);
  color: #475569;
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.category-tags--grid .category-tags-more {
  flex: 0 0 calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  width: calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  max-width: calc((100% - (var(--category-tag-columns, 3) - 1) * 6px) / var(--category-tag-columns, 3));
  min-width: 0;
  box-sizing: border-box;
}

.category-tags-more:hover {
  background: rgba(32, 128, 240, 0.1);
  border-color: rgba(32, 128, 240, 0.35);
  color: #2080f0;
}

.category-tags-caret {
  font-size: 10px;
  opacity: 0.8;
}

.category-tags-popover {
  max-width: 260px;
}

.category-tags-popover-title {
  margin-bottom: 8px;
  font-size: 12px;
  font-weight: 600;
  color: #65717e;
}

.category-tags-popover-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.category-tags-empty {
  display: inline-block;
  line-height: 24px;
}
</style>
