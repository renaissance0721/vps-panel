<script setup lang="ts">
import {
  ref,
  toRefs,
} from 'vue'
import {
  NCard,
  NTag,
  NButton,
  NInput,
  NEmpty,
} from 'naive-ui'
import type {
  OverviewViewState,
} from '../composables/useOverview'
import { userRoleLabel } from '../format'

const props = defineProps<{ model: Pick<OverviewViewState, 'overview' | 'isHealthy' | 'health' | 'state' | 'submitting' | 'createInvitation' | 'generatedLink' | 'invitationRole' | 'copyInvitation' | 'copied' | 'invitations' | 'formatTime' | 'revokeInvitation' | 'passwordChangeRequests' | 'reviewPasswordChangeRequest' | 'backupFile' | 'backupBusy' | 'backupStatus' | 'selectBackup' | 'exportBackup' | 'importBackup'> }>()
const { overview, isHealthy, health, state, submitting, createInvitation, generatedLink, invitationRole, copyInvitation, copied, invitations, formatTime, revokeInvitation, passwordChangeRequests, reviewPasswordChangeRequest, backupFile, backupBusy, backupStatus, selectBackup, exportBackup, importBackup } = toRefs(props.model)

const backupInputRef = ref<HTMLInputElement | null>(null)
const backupDragOver = ref(false)

function openBackupPicker() {
  if (backupBusy.value) return
  backupInputRef.value?.click()
}

function clearBackupFile() {
  if (backupBusy.value) return
  backupFile.value = null
  if (backupInputRef.value) backupInputRef.value.value = ''
}

function onDropBackup(event: DragEvent) {
  backupDragOver.value = false
  if (backupBusy.value) return
  const file = event.dataTransfer?.files?.[0] ?? null
  if (file) backupFile.value = file
}

function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}
</script>

<template>
  <div class="overview-page">
    <div class="overview-summary-grid">
            <n-card title="已注册账号" :bordered="true" class="overview-summary-card">
              <strong class="overview-summary-number">{{ overview?.users.length ?? '—' }}</strong>
            </n-card>
            <n-card title="服务器" :bordered="true" class="overview-summary-card">
              <span class="overview-summary-caption">当前账号可访问</span>
              <strong class="overview-summary-number">{{ overview?.server_count ?? '—' }}</strong>
            </n-card>
            <n-card title="代理节点" :bordered="true" class="overview-summary-card">
              <span class="overview-summary-caption">当前账号可访问</span>
              <strong class="overview-summary-number">{{ overview?.proxy_count ?? '—' }}</strong>
            </n-card>
            <n-card title="配置待同步" :bordered="true" class="overview-summary-card">
              <span class="overview-summary-caption">已下发或等待 Agent 确认</span>
              <strong class="overview-summary-number">{{ overview?.pending_operation_count ?? '—' }}</strong>
            </n-card>
            <n-card title="配置失败" :bordered="true" class="overview-summary-card">
              <span class="overview-summary-caption">需要检查的变更</span>
              <strong class="overview-summary-number">{{ overview?.failed_operation_count ?? '—' }}</strong>
            </n-card>
          </div>
          <div class="dashboard-grid">
            <n-card title="运行状态" :bordered="true">
              <template #header-extra>
                <n-tag v-if="isHealthy" type="success" round>运行正常</n-tag>
              </template>
              <div class="health-grid">
                <div>
                  <span>后端服务</span>
                  <strong>{{ health?.status === 'ok' ? '正常' : '不可用' }}</strong>
                </div>
                <div>
                  <span>SQLite</span>
                  <strong>{{ health?.database === 'ok' ? '已连接' : '不可用' }}</strong>
                </div>
              </div>
            </n-card>

            <n-card v-if="state?.user?.role === 'admin'" title="邀请账号" :bordered="true">
              <p class="card-copy">生成 24 小时有效的一次性注册链接。</p>
			  <div class="invitation-form">
				<label><span>账号等级</span><select v-model="invitationRole" class="settings-input"><option value="vip">VIP用户</option><option value="carpool">拼车用户</option><option value="subscriber">订阅用户</option></select></label>
                <n-button type="primary" :loading="submitting" @click="createInvitation">
                  生成邀请链接
                </n-button>
			  </div>
              <div v-if="generatedLink" class="generated-link">
                <strong>请立即保存，此链接不会再次显示</strong>
                <n-input :value="generatedLink" readonly />
                <n-button secondary @click="copyInvitation">
                  {{ copied ? '已复制' : '复制链接' }}
                </n-button>
              </div>
            </n-card>
          </div>

          <n-card v-if="state?.user?.role === 'admin'" title="有效邀请" :bordered="true">
            <n-empty v-if="invitations.length === 0" description="当前没有未过期的邀请" />
            <div v-else class="invitation-list">
              <div v-for="invitation in invitations" :key="invitation.id" class="invitation-row">
                <div>
                  <strong>邀请 #{{ invitation.id }}</strong>
                  <span>
                    角色：{{ userRoleLabel(invitation.role) }} · {{ invitation.created_by_username }} 创建 ·
                    {{ formatTime(invitation.expires_at) }} 过期
                  </span>
                </div>
                <n-button
                  type="error"
                  secondary
                  size="small"
                  :disabled="submitting"
                  @click="revokeInvitation(invitation.id)"
                >
                  撤销
                </n-button>
              </div>
            </div>
          </n-card>
		  <n-card v-if="state?.user?.role === 'admin'" title="密码重置申请" :bordered="true">
			<n-empty v-if="passwordChangeRequests.length === 0" description="当前没有待审核申请" />
			<div v-else class="invitation-list">
			  <div v-for="request in passwordChangeRequests" :key="request.id" class="invitation-row">
				<div><strong>{{ request.username }}</strong><span>{{ userRoleLabel(request.role) }} · {{ formatTime(request.created_at) }} 提交</span></div>
				<div class="modal-actions"><n-tag type="warning" size="small">待审核</n-tag><n-button size="small" type="error" secondary :disabled="submitting" @click="reviewPasswordChangeRequest(request.id, 'reject')">拒绝</n-button><n-button size="small" type="primary" :disabled="submitting" @click="reviewPasswordChangeRequest(request.id, 'approve')">批准</n-button></div>
			  </div>
			</div>
		  </n-card>
          <n-card v-if="state?.user?.role === 'admin'" title="备份与恢复" :bordered="true">
            <div class="backup-grid">
              <section class="backup-panel">
                <div class="backup-panel-head">
                  <h3>整站备份</h3>
                  <n-tag size="small" :bordered="false">ZIP</n-tag>
                </div>
                <p class="backup-panel-copy">导出的 ZIP 包含 Panel 数据、账号、服务器、Agent 身份、代理节点、中转、客户端、流量和权限等敏感信息，请妥善保管。</p>
                <div class="backup-panel-actions">
                  <n-button type="primary" :loading="backupBusy" @click="exportBackup">导出备份</n-button>
                </div>
              </section>

              <section class="backup-panel">
                <div class="backup-panel-head">
                  <h3>恢复备份</h3>
                  <n-tag size="small" type="warning" :bordered="false">覆盖当前数据</n-tag>
                </div>
                <p class="backup-panel-copy">选择之前导出的整站备份 ZIP 文件，导入后会覆盖当前数据并触发恢复。</p>
                <input
                  ref="backupInputRef"
                  class="backup-file-input"
                  type="file"
                  accept=".zip,application/zip"
                  :disabled="backupBusy"
                  @change="selectBackup"
                />
                <div
                  class="backup-dropzone"
                  :class="{ 'is-drag-over': backupDragOver, 'has-file': !!backupFile, 'is-disabled': backupBusy }"
                  role="button"
                  tabindex="0"
                  @click="openBackupPicker"
                  @keydown.enter.prevent="openBackupPicker"
                  @keydown.space.prevent="openBackupPicker"
                  @dragover.prevent="backupDragOver = !backupBusy"
                  @dragleave="backupDragOver = false"
                  @drop.prevent="onDropBackup"
                >
                  <template v-if="backupFile">
                    <div class="backup-file-meta">
                      <strong class="backup-file-name">{{ backupFile.name }}</strong>
                      <span class="backup-file-size">{{ formatFileSize(backupFile.size) }}</span>
                    </div>
                    <n-button size="tiny" quaternary :disabled="backupBusy" @click.stop="clearBackupFile">清除</n-button>
                  </template>
                  <template v-else>
                    <span class="backup-dropzone-title">点击选择或拖拽 <code>.zip</code> 备份文件</span>
                    <span class="backup-dropzone-hint">仅支持 Panel 导出的整站备份压缩包</span>
                  </template>
                </div>
                <div class="backup-panel-actions">
                  <n-button type="error" :disabled="!backupFile || backupBusy" :loading="backupBusy" @click="importBackup">导入并恢复</n-button>
                </div>
              </section>
            </div>
            <p v-if="backupStatus" class="backup-status" role="status">{{ backupStatus }}</p>
          </n-card>
  </div>
</template>

<style scoped>
.backup-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.backup-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
  border: 1px solid var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface-muted);
}

.backup-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.backup-panel-head h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  color: var(--color-text);
}

.backup-panel-copy {
  margin: 0;
  font-size: 13px;
  line-height: 1.55;
  color: var(--color-text-secondary);
}

.backup-file-input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}

.backup-dropzone {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-height: 76px;
  padding: 12px 14px;
  border: 1px dashed var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface);
  text-align: center;
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease;
}

.backup-dropzone:hover:not(.is-disabled),
.backup-dropzone.is-drag-over {
  border-color: var(--color-primary);
  background: var(--color-primary-soft);
}

.backup-dropzone.has-file {
  flex-direction: row;
  justify-content: space-between;
  text-align: left;
  border-style: solid;
  border-color: var(--color-primary);
}

.backup-dropzone.is-disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.backup-dropzone-title {
  font-size: 13px;
  font-weight: 500;
  color: var(--color-text);
}

.backup-dropzone-hint {
  font-size: 12px;
  color: var(--color-text-secondary);
}

.backup-file-meta {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.backup-file-name {
  font-size: 13px;
  color: var(--color-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.backup-file-size {
  font-size: 12px;
  color: var(--color-text-secondary);
}

.backup-panel-actions {
  margin-top: auto;
  padding-top: 4px;
  display: flex;
  align-items: center;
  gap: 8px;
}

.backup-status {
  margin: 14px 0 0;
  padding: 10px 14px;
  border-radius: var(--radius-control);
  border: 1px solid var(--color-border);
  background: var(--color-primary-soft);
  color: var(--color-text);
  font-size: 13px;
}

@media (max-width: 720px) {
  .backup-grid {
    grid-template-columns: 1fr;
  }
}
</style>
