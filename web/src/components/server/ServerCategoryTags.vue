<script setup lang="ts">
import { computed } from 'vue'
import { NPopover, NTag } from 'naive-ui'
import type { ServerCategory } from '../../types/server'
import { categoryTagColor } from '../../serverCategoryColor'

const props = withDefaults(defineProps<{
  ids?: number[]
  categories?: ServerCategory[]
  limit?: number
  grid?: boolean
  emptyText?: string
}>(), {
  ids: () => [],
  categories: () => [],
  limit: 0,
  grid: false,
  emptyText: '',
})

const matched = computed(() => props.categories.filter(c => props.ids.includes(c.id)))
const hasOverflow = computed(() => props.limit > 0 && matched.value.length > props.limit)
const visibleItems = computed(() => (
  hasOverflow.value ? matched.value.slice(0, Math.max(1, props.limit - 1)) : matched.value
))
const overflowCount = computed(() => Math.max(0, matched.value.length - visibleItems.value.length))
const titleText = computed(() => matched.value.map(item => item.name).join('、'))
</script>

<template>
  <span
    v-if="matched.length"
    class="category-tags"
    :class="{ 'category-tags--grid': grid }"
    :style="grid ? { '--category-tag-columns': String(Math.max(1, limit || 3)) } : undefined"
    :title="titleText"
  >
    <n-tag
      v-for="item in visibleItems"
      :key="item.id"
      size="small"
      class="category-tag-item"
      :color="categoryTagColor(item.id)"
      :title="item.name"
    >
      {{ item.name }}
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
          :aria-label="`展开全部 ${matched.length} 个标签`"
          @click.stop
        >
          <span>+{{ overflowCount }}</span>
          <span class="category-tags-caret" aria-hidden="true">▾</span>
        </button>
      </template>
      <div class="category-tags-popover" @click.stop>
        <div class="category-tags-popover-title">全部标签（{{ matched.length }}）</div>
        <div class="category-tags-popover-list">
          <n-tag
            v-for="item in matched"
            :key="item.id"
            size="small"
            :color="categoryTagColor(item.id)"
          >
            {{ item.name }}
          </n-tag>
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
  gap: 5px;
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
  gap: 4px;
  width: 100%;
  height: 20px;
}

.category-tags--grid :deep(.n-tag) {
  flex: 0 0 calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
  width: calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
  max-width: calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
  min-width: 0;
  height: 20px;
  padding: 0 4px;
  font-size: 11px;
  line-height: 18px;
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
  gap: 1px;
  height: 20px;
  padding: 0 4px;
  border: 1px solid rgba(15, 23, 42, 0.12);
  border-radius: var(--n-border-radius, 3px);
  background: rgba(15, 23, 42, 0.04);
  color: #475569;
  font-size: 11px;
  line-height: 1;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.category-tags--grid .category-tags-more {
  flex: 0 0 calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
  width: calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
  max-width: calc((100% - (var(--category-tag-columns, 4) - 1) * 4px) / var(--category-tag-columns, 4));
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
