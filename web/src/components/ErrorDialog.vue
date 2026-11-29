<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NCard, NModal } from 'naive-ui'

const props = defineProps<{ message: string }>()
const emit = defineEmits<{ 'update:message': [value: string] }>()
const copied = ref(false)
const copyFailed = ref(false)
watch(() => props.message, () => { copied.value = false; copyFailed.value = false })
async function copy() {
  try { await navigator.clipboard.writeText(props.message); copied.value = true; copyFailed.value = false } catch { copied.value = false; copyFailed.value = true }
}
</script>

<template>
  <n-modal :show="!!message" :z-index="10000" :mask-closable="true" :close-on-esc="true" @update:show="value => { if (!value) emit('update:message', '') }">
    <n-card title="操作失败" class="error-dialog" closable @close="emit('update:message', '')">
      <pre class="error-dialog-message">{{ message }}</pre>
      <p v-if="copyFailed" role="alert">复制失败，请手动选择并复制报错内容。</p>
      <div class="error-dialog-actions"><n-button @click="copy">{{ copied ? '已复制' : '复制报错' }}</n-button><n-button type="primary" @click="emit('update:message', '')">关闭</n-button></div>
    </n-card>
  </n-modal>
</template>

<style scoped>
.error-dialog { width: min(640px, 92vw); }
.error-dialog-message { white-space: pre-wrap; overflow-wrap: anywhere; max-height: 55vh; overflow: auto; font: inherit; }
.error-dialog-actions { display: flex; justify-content: flex-end; gap: 8px; }
</style>
