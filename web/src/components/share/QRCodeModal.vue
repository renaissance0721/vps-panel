<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import { ref, watch } from 'vue'
import { NButton, NCard, NModal, NSpin } from 'naive-ui'
import QRCode from 'qrcode'

const props = defineProps<{
  show: boolean
  uri: string
  title: string
  subtitle?: string
  modalTitle?: string
  instruction?: string
  links?: { label: string; value: string }[]
}>()
const emit = defineEmits<{ 'update:show': [show: boolean] }>()

const image = ref('')
const error = ref('')
const failed = ref(false)
const selectedURI = ref('')
let generation = 0

watch([() => props.show, () => props.uri, () => props.links], async ([show]) => {
  if (show) selectedURI.value = props.links?.[0]?.value || props.uri
}, { immediate: true, deep: true })

watch([() => props.show, selectedURI, () => props.uri], async ([show]) => {
  const uri = selectedURI.value || props.uri
  const current = ++generation
  image.value = ''
  error.value = ''
  failed.value = false
  if (!show || !uri) return
  try {
    const result = await QRCode.toDataURL(uri, {
      errorCorrectionLevel: 'M',
      margin: 2,
      width: 280,
    })
    if (current === generation && props.show && (selectedURI.value || props.uri) === uri) image.value = result
  } catch {
    if (current === generation && props.show && (selectedURI.value || props.uri) === uri) { error.value = '二维码生成失败'; failed.value = true }
  }
}, { immediate: true })

function setShow(show: boolean) {
  if (!show) {
    generation++
    image.value = ''
    error.value = ''
  }
  emit('update:show', show)
}
</script>

<template>
  <n-modal :show="show" @update:show="setShow">
    <n-card class="qr-modal-card" :title="modalTitle || '二维码'" :bordered="false" closable @close="setShow(false)">
      <div class="qr-modal-content">
        <strong>{{ title }}</strong>
        <small v-if="subtitle">{{ subtitle }}</small>
        <label v-if="links?.length" class="qr-link-choice">
          <span>订阅格式</span>
          <select v-model="selectedURI" class="settings-input">
            <option v-for="link in links" :key="link.value" :value="link.value">{{ link.label }}</option>
          </select>
        </label>
        <ErrorDialog v-model:message="error" />
        <p v-if="failed">二维码暂不可用，请使用链接。</p>
        <img v-else-if="image" class="qr-modal-image" :src="image" :alt="`${title} 二维码`" />
        <n-spin v-else-if="show && uri" size="small" />
        <p>{{ instruction || '使用支持该协议的客户端扫描二维码即可导入' }}</p>
      </div>
      <div class="modal-actions"><n-button @click="setShow(false)">关闭</n-button></div>
    </n-card>
  </n-modal>
</template>

<style scoped>
.qr-modal-card {
  width: min(380px, calc(100vw - 32px));
}

.qr-modal-content {
  display: grid;
  justify-items: center;
  gap: 10px;
  text-align: center;
}

.qr-modal-content small,
.qr-modal-content p {
  color: #65717e;
}

.qr-modal-content p {
  margin: 0;
  font-size: 13px;
}

.qr-modal-image {
  width: 280px;
  max-width: 100%;
  height: auto;
  background: #fff;
}

.qr-link-choice {
  width: 100%;
  display: grid;
  gap: 6px;
  text-align: left;
}
</style>
