<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
import {
  authApi,
  certificateAssetsApi,
  certificateUsagesApi,
  type CertificateAsset,
  type CertificateUsage,
  type CertificateUsageBinding,
  type CertificateUsageType
} from '@/api'
import { useMobile } from '@/composables/useMobile'

defineOptions({
  name: 'EntryCertificatesView'
})

interface UsageDefinition {
  type: CertificateUsageType
  title: string
}

const usageDefinitions: UsageDefinition[] = [
  { type: 'webui_https', title: 'WebUI HTTPS' },
  { type: 'frpc_tls', title: 'frpc TLS' }
]

const router = useRouter()
const { isMobile } = useMobile()

// Auth state
const checking = ref(true)
const authenticated = ref(false)

// Data
const usages = ref<CertificateUsage[]>([])
const assets = ref<CertificateAsset[]>([])
const loading = ref(false)
const error = ref('')

// Binding dialog
const bindingDialogVisible = ref(false)
const bindingFormRef = ref<FormInstance>()
const bindingSubmitting = ref(false)
const bindingForm = ref({
  usage_type: 'webui_https' as CertificateUsageType,
  asset_id: null as number | null
})
const bindingFormRules: FormRules = {
  asset_id: [{ required: true, message: '请选择证书', trigger: 'change' }]
}

const bindingUsage = computed(() => currentUsage(bindingForm.value.usage_type))

const availableAssets = computed(() => {
  const boundIDs = new Set(bindingUsage.value.bindings.map(item => item.asset_id))
  return assets.value.filter(item => (
    item.asset_type === 'certificate' && item.key_present && !boundIDs.has(item.id)
  ))
})

const modalLayerComponent = computed(() => (isMobile.value ? 'el-drawer' : 'el-dialog'))

const modalLayerProps = computed(() => (
  isMobile.value
    ? { direction: 'btt', size: '70%' }
    : { width: '460px' }
))

function emptyUsage(usageType: CertificateUsageType): CertificateUsage {
  return { usage_type: usageType, status: 'unbound', bindings: [] }
}

function currentUsage(usageType: CertificateUsageType): CertificateUsage {
  return usages.value.find(item => item.usage_type === usageType) || emptyUsage(usageType)
}

function replaceUsage(item?: CertificateUsage) {
  if (!item) {
    return
  }
  const existing = usages.value.some(usage => usage.usage_type === item.usage_type)
  usages.value = existing
    ? usages.value.map(usage => (usage.usage_type === item.usage_type ? item : usage))
    : [...usages.value, item]
}

function usageStatusLabel(status: CertificateUsage['status']): string {
  switch (status) {
    case 'enabled':
      return '已启用'
    case 'warning':
      return '警告'
    case 'broken':
      return '证书无效'
    case 'unbound':
    default:
      return '未绑定'
  }
}

function usageStatusTagType(status: CertificateUsage['status']): 'success' | 'info' | 'warning' | 'danger' {
  switch (status) {
    case 'enabled':
      return 'success'
    case 'warning':
      return 'warning'
    case 'broken':
      return 'danger'
    default:
      return 'info'
  }
}

function bindingStatusLabel(status: CertificateUsageBinding['status']): string {
  switch (status) {
    case 'enabled':
      return '正常'
    case 'warning':
      return '警告'
    case 'broken':
      return '证书无效'
    case 'disabled':
    default:
      return '已禁用'
  }
}

function bindingStatusTagType(status: CertificateUsageBinding['status']): 'success' | 'info' | 'warning' | 'danger' {
  switch (status) {
    case 'enabled':
      return 'success'
    case 'warning':
      return 'warning'
    case 'broken':
      return 'danger'
    default:
      return 'info'
  }
}

function usageSummary(usage: CertificateUsage): string {
  if (usage.bindings.length === 0) {
    return '未绑定证书'
  }
  const defaultBinding = usage.bindings.find(item => item.is_default)
  const suffix = defaultBinding ? `，默认 ${defaultBinding.asset_name}` : ''
  return `已绑定 ${usage.bindings.length} 张${suffix}`
}

function formatNames(binding: CertificateUsageBinding): string {
  const names = [...binding.dns_names, ...binding.ip_addresses]
  return names.length > 0 ? names.join(', ') : '-'
}

function formatEffectiveNames(binding: CertificateUsageBinding): string {
  return binding.effective_names.length > 0 ? binding.effective_names.join(', ') : '被其他证书覆盖'
}

function formatNotAfter(value?: string): string {
  if (!value) {
    return '-'
  }
  const parsed = new Date(value.replace(' ', 'T') + (value.includes('Z') ? '' : 'Z'))
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleDateString()
}

function buildAssetOptionLabel(asset: CertificateAsset): string {
  const commonName = asset.common_name?.trim()
  if (commonName) {
    return `${asset.name} (${commonName})`
  }
  return asset.name
}

function currentLocationProtocol(): 'http:' | 'https:' | '' {
  if (typeof window === 'undefined') {
    return ''
  }
  return window.location.protocol === 'https:' ? 'https:' : 'http:'
}

function scheduleWebUIProtocolRedirect(protocol: 'http:' | 'https:') {
  if (typeof window === 'undefined') {
    return
  }

  const targetURL = new URL(window.location.href)
  targetURL.protocol = protocol
  window.setTimeout(() => {
    window.location.replace(targetURL.toString())
  }, 400)
}

function handleWebUIProtocolAfterChange(usage?: CertificateUsage) {
  if (!usage || usage.usage_type !== 'webui_https') {
    return false
  }

  if (usage.bindings.length === 0) {
    if (currentLocationProtocol() === 'https:') {
      ElMessage.success('WebUI 将切回 HTTP')
      scheduleWebUIProtocolRedirect('http:')
      return true
    }
    return false
  }

  if (currentLocationProtocol() !== 'https:') {
    ElMessage.success('WebUI 将切换到 HTTPS')
    scheduleWebUIProtocolRedirect('https:')
    return true
  }
  return false
}

// Lifecycle
onMounted(async () => {
  const authResult = await authApi.state()
  checking.value = false

  if (!authResult.data) {
    error.value = '无法检查认证状态'
    return
  }

  if (!authResult.data.initialized) {
    router.replace({ name: 'Init' })
    return
  }

  if (!authResult.data.authenticated) {
    router.replace({ name: 'Login' })
    return
  }

  authenticated.value = true
  await loadData()
})

async function loadData() {
  loading.value = true
  error.value = ''

  const [usagesResult, assetsResult] = await Promise.all([
    certificateUsagesApi.list(),
    certificateAssetsApi.list()
  ])
  loading.value = false

  if (usagesResult.error) {
    error.value = usagesResult.error
    return
  }
  if (assetsResult.error) {
    error.value = assetsResult.error
    return
  }

  usages.value = usagesResult.data?.items || []
  assets.value = assetsResult.data?.items || []
}

// Binding dialog
function openBindingDialog(usageType: CertificateUsageType) {
  const usage = currentUsage(usageType)
  const candidates = assets.value.filter(item => (
    item.asset_type === 'certificate' &&
    item.key_present &&
    !usage.bindings.some(binding => binding.asset_id === item.id)
  ))
  if (candidates.length === 0) {
    ElMessage.error('暂无可绑定的证书，请先导入或生成带私钥的证书')
    return
  }

  bindingForm.value = {
    usage_type: usageType,
    asset_id: candidates[0]?.id ?? null
  }
  bindingDialogVisible.value = true
  nextTick(() => bindingFormRef.value?.clearValidate())
}

async function submitBinding() {
  const valid = await bindingFormRef.value?.validate().catch(() => false)
  if (!valid || !bindingForm.value.asset_id) {
    return
  }

  const usageType = bindingForm.value.usage_type
  bindingSubmitting.value = true
  try {
    const result = await certificateUsagesApi.add(usageType, bindingForm.value.asset_id)
    if (result.error || !result.data) {
      ElMessage.error(result.error || '绑定失败')
      return
    }

    replaceUsage(result.data.item)
    bindingDialogVisible.value = false

    if (handleWebUIProtocolAfterChange(result.data.item)) {
      return
    }
    ElMessage.success('绑定成功')
    await loadData()
  } finally {
    bindingSubmitting.value = false
  }
}

async function handleRemove(usageType: CertificateUsageType, binding: CertificateUsageBinding) {
  try {
    await ElMessageBox.confirm(
      `确定移除证书 ${binding.asset_name} 吗？`,
      '移除证书',
      {
        confirmButtonText: '移除',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }

  bindingSubmitting.value = true
  try {
    const result = await certificateUsagesApi.remove(usageType, binding.asset_id)
    if (result.error || !result.data) {
      ElMessage.error(result.error || '移除失败')
      return
    }

    replaceUsage(result.data.item)

    if (handleWebUIProtocolAfterChange(result.data.item)) {
      return
    }
    ElMessage.success('已移除')
    await loadData()
  } finally {
    bindingSubmitting.value = false
  }
}

async function handleClear(usageType: CertificateUsageType) {
  const usage = currentUsage(usageType)
  if (usage.bindings.length === 0) {
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定解绑 ${usageDefinitions.find(item => item.type === usageType)?.title || usageType} 的全部 ${usage.bindings.length} 张证书吗？`,
      '全部解绑',
      {
        confirmButtonText: '解绑',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }

  bindingSubmitting.value = true
  try {
    const result = await certificateUsagesApi.clear(usageType)
    if (result.error || !result.data) {
      ElMessage.error(result.error || '解绑失败')
      return
    }

    replaceUsage(result.data.item)

    if (handleWebUIProtocolAfterChange(result.data.item)) {
      return
    }
    ElMessage.success('已解绑')
    await loadData()
  } finally {
    bindingSubmitting.value = false
  }
}
</script>

<template>
  <el-container
    v-loading="checking || loading"
    element-loading-text="加载入口证书..."
    direction="vertical"
    :class="['entry-certificates-view', { 'entry-certificates-view-mobile': isMobile }]"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="loadData">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated">
      <el-space direction="vertical" fill size="small" class="usage-list">
        <el-card
          v-for="definition in usageDefinitions"
          :key="definition.type"
          class="usage-card"
        >
          <div class="usage-header">
            <div class="usage-heading">
              <span class="usage-title">{{ definition.title }}</span>
              <el-tag size="small" :type="usageStatusTagType(currentUsage(definition.type).status)">
                {{ usageStatusLabel(currentUsage(definition.type).status) }}
              </el-tag>
              <span class="usage-summary">{{ usageSummary(currentUsage(definition.type)) }}</span>
            </div>
            <div :class="['usage-actions', { 'usage-actions-mobile': isMobile }]">
              <el-button size="small" type="primary" @click="openBindingDialog(definition.type)">
                绑定证书
              </el-button>
              <el-button
                size="small"
                :disabled="currentUsage(definition.type).bindings.length === 0"
                @click="handleClear(definition.type)"
              >
                全部解绑
              </el-button>
            </div>
          </div>

          <el-table
            v-if="!isMobile && currentUsage(definition.type).bindings.length > 0"
            :data="currentUsage(definition.type).bindings"
            size="small"
            class="binding-table"
          >
            <el-table-column label="证书" min-width="200">
              <template #default="{ row }">
                <div class="binding-name">
                  {{ row.asset_name }}
                  <el-tag v-if="row.is_default" size="small" type="info" class="binding-default">默认</el-tag>
                </div>
                <div class="binding-meta">{{ formatNames(row) }}</div>
              </template>
            </el-table-column>
            <el-table-column label="生效域名" min-width="220">
              <template #default="{ row }">{{ formatEffectiveNames(row) }}</template>
            </el-table-column>
            <el-table-column label="到期" width="120">
              <template #default="{ row }">{{ formatNotAfter(row.not_after) }}</template>
            </el-table-column>
            <el-table-column label="状态" width="150">
              <template #default="{ row }">
                <el-tag size="small" :type="bindingStatusTagType(row.status)">
                  {{ bindingStatusLabel(row.status) }}
                </el-tag>
                <div v-if="row.status_reason" class="binding-meta">{{ row.status_reason }}</div>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="90" fixed="right">
              <template #default="{ row }">
                <el-button
                  link
                  type="danger"
                  :loading="bindingSubmitting"
                  @click="handleRemove(definition.type, row)"
                >
                  移除
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-space
            v-else-if="isMobile && currentUsage(definition.type).bindings.length > 0"
            direction="vertical"
            fill
            size="small"
            class="binding-list"
          >
            <el-card
              v-for="binding in currentUsage(definition.type).bindings"
              :key="binding.asset_id"
              class="binding-card"
            >
              <div class="binding-card-header">
                <span class="binding-name">{{ binding.asset_name }}</span>
                <el-tag size="small" :type="bindingStatusTagType(binding.status)">
                  {{ bindingStatusLabel(binding.status) }}
                </el-tag>
              </div>
              <div class="binding-meta">默认：{{ binding.is_default ? '是' : '否' }}</div>
              <div class="binding-meta">证书域名：{{ formatNames(binding) }}</div>
              <div class="binding-meta">生效域名：{{ formatEffectiveNames(binding) }}</div>
              <div class="binding-meta">到期：{{ formatNotAfter(binding.not_after) }}</div>
              <div v-if="binding.status_reason" class="binding-meta">{{ binding.status_reason }}</div>
              <div class="binding-card-actions">
                <el-button
                  size="small"
                  type="danger"
                  plain
                  :loading="bindingSubmitting"
                  @click="handleRemove(definition.type, binding)"
                >
                  移除
                </el-button>
              </div>
            </el-card>
          </el-space>

          <el-empty
            v-else
            description="未绑定证书"
            :image-size="60"
          />
        </el-card>
      </el-space>

      <component
        :is="modalLayerComponent"
        :class="{ 'mobile-modal-drawer': isMobile }"
        v-model="bindingDialogVisible"
        title="绑定证书"
        :close-on-click-modal="false"
        v-bind="modalLayerProps"
      >
        <el-form
          :class="{ 'mobile-form': isMobile }"
          ref="bindingFormRef"
          :model="bindingForm"
          :rules="bindingFormRules"
          :label-width="isMobile ? 'auto' : '80px'"
          :label-position="isMobile ? 'top' : 'right'"
        >
          <el-form-item label="使用点">
            <el-input
              :model-value="usageDefinitions.find(item => item.type === bindingForm.usage_type)?.title || ''"
              readonly
            />
          </el-form-item>
          <el-form-item label="证书" prop="asset_id">
            <el-select
              v-model="bindingForm.asset_id"
              placeholder="请选择证书"
              class="full-width"
            >
              <el-option
                v-for="asset in availableAssets"
                :key="asset.id"
                :label="buildAssetOptionLabel(asset)"
                :value="asset.id"
              />
            </el-select>
          </el-form-item>
        </el-form>

        <el-alert
          v-if="bindingForm.usage_type === 'webui_https'"
          type="info"
          :closable="false"
          show-icon
          class="binding-alert"
        >
          <template #title>绑定后会切换到 HTTPS</template>
          当前浏览器会自动跳转到同地址的 HTTPS。
        </el-alert>

        <template #footer>
          <el-button @click="bindingDialogVisible = false">取消</el-button>
          <el-button type="primary" :loading="bindingSubmitting" @click="submitBinding">
            保存
          </el-button>
        </template>
      </component>
    </template>
  </el-container>
</template>

<style scoped>
.entry-certificates-view {
  height: 100%;
}

.usage-list {
  width: 100%;
  flex: 0 0 auto;
}

.usage-card {
  width: 100%;
}

.usage-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
  flex-wrap: wrap;
}

.usage-heading {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
  flex-wrap: wrap;
}

.usage-title {
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.usage-summary {
  color: var(--el-text-color-secondary);
  font-size: var(--el-font-size-small);
}

.usage-actions {
  display: flex;
  gap: var(--spacing-xs);
  justify-content: flex-end;
}

.usage-actions-mobile {
  justify-content: flex-start;
  margin-top: var(--spacing-sm);
}

.binding-table {
  width: 100%;
  margin-top: var(--spacing-md);
}

.binding-name {
  display: flex;
  align-items: center;
  gap: var(--spacing-xs);
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.binding-default {
  font-weight: 400;
}

.binding-meta {
  margin-top: var(--spacing-xs);
  color: var(--el-text-color-secondary);
  font-size: var(--el-font-size-small);
}

.binding-list {
  width: 100%;
  margin-top: var(--spacing-md);
}

.binding-card {
  width: 100%;
}

.binding-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
}

.binding-card-actions {
  display: flex;
  justify-content: flex-end;
  margin-top: var(--spacing-sm);
}

.full-width {
  width: 100%;
}

.binding-alert {
  margin-top: var(--spacing-md);
}
</style>
