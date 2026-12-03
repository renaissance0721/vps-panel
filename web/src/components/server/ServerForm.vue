<script setup lang="ts">
import ErrorDialog from '../ErrorDialog.vue'
import { computed, ref, toRefs } from 'vue'
import { NButton, NCard, NInput, NModal, NSelect, NSwitch } from 'naive-ui'
import type { ServersViewState } from '../../composables/useServers'
import { countryOptions, filterCountry } from '../../country'
import { userRoleLabel } from '../../format'
import { renewalPeriodOptions } from '../../server'
import { SERVER_NAMING_PRESETS, formatServerName } from '../../serverNaming'
import type { ServerCategory } from '../../types/server'

const props = withDefaults(defineProps<{
  categories?: ServerCategory[]
  model: Pick<ServersViewState,
    | 'createServerModalOpen'
    | 'createServerFormError'
    | 'createServerRecord'
    | 'closeCreateServerModal'
    | 'resetCreateServerForm'
    | 'createServerName'
    | 'createServerCategoryIDs'
    | 'createServerVendor'
    | 'createServerCountryCode'
    | 'serverNamingTemplate'
    | 'setServerNamingTemplate'
    | 'applyGeneratedServerName'
    | 'createServerBoundDomainIPv4'
    | 'createServerBoundDomainIPv6'
    | 'createServerVisibility'
    | 'createServerAccessUserIDs'
    | 'createServerExpiration'
    | 'createServerRenewalPeriod'
    | 'createServerAutoRenew'
    | 'createServerTrafficLimit'
    | 'createServerTrafficUnit'
    | 'createServerTrafficCountMode'
    | 'createServerTrafficResetDay'
    | 'createServerTrafficResetTime'
    | 'submitting'
    | 'ensureCreateCurrentUser'
    | 'serverAccessUsers'
    | 'state'
  >
}>(), { categories: () => [] })

const {
  createServerModalOpen, createServerFormError, createServerRecord, closeCreateServerModal,
  resetCreateServerForm, createServerName, createServerVendor, createServerCountryCode,
  createServerCategoryIDs,
  serverNamingTemplate, setServerNamingTemplate, applyGeneratedServerName,
  createServerBoundDomainIPv4, createServerBoundDomainIPv6, createServerVisibility, createServerAccessUserIDs,
  createServerExpiration, createServerRenewalPeriod, createServerAutoRenew, createServerTrafficLimit,
  createServerTrafficUnit, createServerTrafficCountMode, createServerTrafficResetDay,
  createServerTrafficResetTime, submitting, ensureCreateCurrentUser, serverAccessUsers, state,
} = toRefs(props.model)

const namingRuleOpen = ref(false)
const generatedNamePreview = computed(() => (
  formatServerName(serverNamingTemplate.value, createServerCountryCode.value, createServerVendor.value)
))
const samplePreview = computed(() => (
  formatServerName(serverNamingTemplate.value, createServerCountryCode.value || 'JP', createServerVendor.value || 'AWS')
))

function onAfterLeave() {
  namingRuleOpen.value = false
  resetCreateServerForm.value()
}
</script>

<template>
  <n-modal
    v-model:show="createServerModalOpen"
    :mask-closable="!submitting"
    :close-on-esc="!submitting"
    @after-leave="onAfterLeave"
  >
    <n-card class="server-create-modal-card" title="新增服务器" :bordered="false" closable @close="closeCreateServerModal">
      <form class="server-create-form" @submit.prevent="createServerRecord">
        <ErrorDialog v-model:message="createServerFormError" />

        <fieldset class="server-create-section server-create-primary">
          <legend>基本信息</legend>
          <label class="server-field-full"><span>分类</span><n-select v-model:value="createServerCategoryIDs" multiple filterable clearable :options="categories.map(c => ({ label: c.name, value: c.id }))" :disabled="submitting" placeholder="选择分类" /></label>
          <label>
            <span>商家名字</span>
            <n-input v-model:value="createServerVendor" maxlength="60" placeholder="例如：AWS、RackNerd、DMIT" :disabled="submitting" />
          </label>
          <label>
            <span>地区</span>
            <n-select
              v-model:value="createServerCountryCode"
              filterable
              clearable
              :options="countryOptions"
              :filter="filterCountry"
              placeholder="选择地区（留空自动识别）"
              :disabled="submitting"
            />
          </label>

          <div class="server-name-field">
            <div class="server-name-header">
              <span class="server-field-label">名称</span>
              <n-button
                size="tiny"
                quaternary
                type="primary"
                attr-type="button"
                :disabled="submitting"
                @click="namingRuleOpen = !namingRuleOpen"
              >
                {{ namingRuleOpen ? '收起规则' : '命名规则' }}
              </n-button>
            </div>
            <div class="server-name-input-row">
              <n-input
                v-model:value="createServerName"
                maxlength="100"
                :placeholder="generatedNamePreview ? `留空将自动命名为：${generatedNamePreview}` : '输入自定义名称，或填写商家/地区后一键命名'"
                :disabled="submitting"
              />
              <n-button
                secondary
                attr-type="button"
                :disabled="submitting || !generatedNamePreview"
                @click="applyGeneratedServerName"
              >
                一键命名
              </n-button>
            </div>
            <div v-if="namingRuleOpen" class="naming-rule-panel">
              <div class="naming-rule-header">
                <span class="naming-rule-title">自定义命名规则</span>
                <span class="naming-rule-preview">预览：<strong>{{ samplePreview || '—' }}</strong></span>
              </div>
              <n-input
                :value="serverNamingTemplate"
                size="small"
                maxlength="60"
                placeholder="{region} | {vendor}"
                :disabled="submitting"
                @update:value="setServerNamingTemplate"
              />
              <div class="naming-rule-presets">
                <n-button
                  v-for="preset in SERVER_NAMING_PRESETS"
                  :key="preset.template"
                  size="tiny"
                  :type="serverNamingTemplate === preset.template ? 'primary' : 'default'"
                  secondary
                  attr-type="button"
                  :disabled="submitting"
                  @click="setServerNamingTemplate(preset.template)"
                >
                  {{ preset.label }}
                </n-button>
              </div>
              <small class="form-help">可用变量：<code>{region}</code> 地区中文、<code>{code}</code> 地区代码、<code>{vendor}</code> 商家名。</small>
            </div>
          </div>

          <label class="server-field-full">
            <span>到期日期（可选）</span>
            <input v-model="createServerExpiration" class="date-input server-date-input" type="date" :disabled="submitting" />
            <small class="form-help">留空表示不限；设置后按 Asia/Shanghai 当日 23:59:59 到期。</small>
          </label>
        </fieldset>

        <details class="server-create-advanced">
          <summary>更多可选设置（域名、访问控制、续费与流量）</summary>
          <div class="server-create-advanced-body">
            <fieldset class="server-create-section">
              <legend>绑定域名</legend>
              <label>
                <span>IPv4 已绑定域名（可选）</span>
                <n-input v-model:value="createServerBoundDomainIPv4" maxlength="254" placeholder="例如：v4.jp.example.com" :disabled="submitting" />
                <small class="form-help">新增代理节点或中转时，可作为 IPv4 入口地址。</small>
              </label>
              <label>
                <span>IPv6 已绑定域名（可选）</span>
                <n-input v-model:value="createServerBoundDomainIPv6" maxlength="254" placeholder="例如：v6.jp.example.com" :disabled="submitting" />
                <small class="form-help">尚未收到 Agent 网络信息，暂时无法确认 IPv6 状态；可提前保存绑定域名。</small>
              </label>
            </fieldset>

            <fieldset class="server-create-section">
              <legend>访问控制</legend>
              <label>
                <span>访问范围</span>
                <select v-model="createServerVisibility" class="settings-input" :disabled="submitting" @change="ensureCreateCurrentUser">
                  <option value="public">公开（所有管理账号）</option>
                  <option value="private">私有（仅指定账号）</option>
                </select>
              </label>
              <fieldset v-if="createServerVisibility === 'private'" class="server-access-users">
                <legend>允许访问的管理账号</legend>
                <label v-for="user in serverAccessUsers" :key="user.id" class="server-access-user">
                  <input v-model="createServerAccessUserIDs" type="checkbox" :value="user.id" :disabled="submitting || user.id === state?.user?.id" />
                  <span>{{ user.username }}（{{ userRoleLabel(user.role) }}）</span>
                </label>
              </fieldset>
              <p v-if="createServerVisibility === 'private'" class="switch-help">当前账号会自动保留访问权限。</p>
            </fieldset>

            <fieldset class="server-create-section">
              <legend>续费设置</legend>
              <label>
                <span>续费周期</span>
                <n-select v-model:value="createServerRenewalPeriod" :options="renewalPeriodOptions" :disabled="submitting" />
              </label>
              <div class="switch-field server-renewal-switch">
                <span>自动续费</span>
                <n-switch
                  v-model:value="createServerAutoRenew"
                  :disabled="submitting || !createServerExpiration || createServerRenewalPeriod === 0"
                  :title="!createServerExpiration || createServerRenewalPeriod === 0 ? '请先设置到期日期和续费周期' : '仅顺延 Panel 中记录的到期日期，不会向 VPS 商家付款。'"
                />
              </div>
            </fieldset>

            <fieldset class="server-create-section">
              <legend>流量设置</legend>
              <label>
                <span>月流量额度</span>
                <div class="traffic-limit-input">
                  <input v-model="createServerTrafficLimit" class="settings-input" type="number" min="0" step="any" placeholder="例如 500，留空表示不限" :disabled="submitting" />
                  <select v-model="createServerTrafficUnit" class="settings-input" aria-label="月流量额度单位" :disabled="submitting">
                    <option value="G">G</option>
                    <option value="T">T</option>
                  </select>
                </div>
              </label>
              <label>
                <span>流量统计方式</span>
                <select v-model="createServerTrafficCountMode" class="settings-input" :disabled="submitting">
                  <option value="single">单向（TX）</option>
                  <option value="bidirectional">双向（RX + TX）</option>
                </select>
              </label>
              <label>
                <span>重置日期</span>
                <input v-model.number="createServerTrafficResetDay" class="settings-input" type="number" min="1" max="31" :disabled="submitting" />
              </label>
              <label>
                <span>重置时间</span>
                <input v-model="createServerTrafficResetTime" class="settings-input" type="time" :disabled="submitting" />
              </label>
              <small class="form-help">重置时间按 Asia/Shanghai 计算；当月没有该日期时使用当月最后一天。</small>
            </fieldset>
          </div>
        </details>

        <div class="expiration-modal-actions">
          <n-button size="small" secondary :disabled="submitting" @click="closeCreateServerModal">取消</n-button>
          <n-button size="small" type="primary" attr-type="submit" :loading="submitting">新增服务器</n-button>
        </div>
      </form>
    </n-card>
  </n-modal>
</template>

<style scoped>
.server-create-primary {
  gap: 14px 12px;
}

.server-name-field,
.server-field-full {
  grid-column: 1 / -1;
}

.server-name-field {
  display: grid;
  gap: 8px;
  width: 100%;
}

.server-name-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.server-field-label {
  color: #47525d;
  font-size: 14px;
  font-weight: 600;
}

.server-name-input-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px;
  align-items: center;
}

.naming-rule-panel {
  display: grid;
  gap: 8px;
  margin-top: 2px;
  padding: 12px;
  border: 1px dashed var(--color-border);
  border-radius: var(--radius-control);
  background: var(--color-surface-muted);
}

.naming-rule-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.naming-rule-title {
  font-size: 13px;
  font-weight: 600;
  color: #47525d;
}

.naming-rule-preview {
  font-size: 12px;
  color: var(--color-text-secondary);
}

.naming-rule-presets {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.server-date-input {
  width: 100%;
  height: 34px;
  box-sizing: border-box;
  padding: 0 12px;
  font-size: 14px;
}

.server-create-advanced {
  border: 1px solid var(--color-border);
  border-radius: var(--radius-card);
  background: var(--color-surface-muted);
  padding: 12px 14px;
}

.server-create-advanced > summary {
  cursor: pointer;
  font-size: 13px;
  font-weight: 600;
  color: var(--color-text-secondary);
}

.server-create-advanced-body {
  display: grid;
  gap: 14px;
  margin-top: 14px;
}

.server-renewal-switch {
  align-self: end;
  min-height: 34px;
  box-sizing: border-box;
  padding-top: 0;
  padding-bottom: 0;
}
</style>
