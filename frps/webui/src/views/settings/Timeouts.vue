<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  authApi,
  timeoutSettingsApi,
  type TimeoutSettingsHistoryItem,
  type TimeoutSettingsKey,
  type TimeoutSettingsState,
  type TimeoutSettingsValues
} from '@/api'
import { useMobile } from '@/composables/useMobile'

defineOptions({
  name: 'SettingsTimeoutsView'
})

interface TimeoutField {
  key: TimeoutSettingsKey
  label: string
  unit: 'ms' | 's'
  step: number
  effective: string
}

const fields: TimeoutField[] = [
  { key: 'control_read_ms', label: '控制面读超时', unit: 's', step: 0.5, effective: '新连接' },
  { key: 'control_write_ms', label: '控制面写超时', unit: 's', step: 0.5, effective: '下一次写' },
  { key: 'control_challenge_ttl_ms', label: '登录挑战有效期', unit: 's', step: 1, effective: '新挑战' },
  { key: 'heartbeat_interval_ms', label: '心跳间隔', unit: 's', step: 1, effective: '新会话' },
  { key: 'tcp_work_acquire_wait_ms', label: '工作连接等待', unit: 'ms', step: 50, effective: '下一条公网连接' },
  { key: 'udp_idle_ms', label: 'UDP 会话空闲', unit: 's', step: 1, effective: '新 UDP 会话' },
  { key: 'udp_idle_sweep_ms', label: 'UDP 空闲扫描间隔', unit: 's', step: 0.1, effective: '下一轮清理' },
  { key: 'runtime_scan_poll_ms', label: '运行时扫描间隔', unit: 's', step: 1, effective: '下一轮扫描' },
  { key: 'network_snapshot_poll_ms', label: '网络快照间隔', unit: 's', step: 1, effective: '下一轮采集' },
  { key: 'cert_validate_interval_ms', label: '入口证书校验间隔', unit: 's', step: 60, effective: '下一次校验' },
  { key: 'management_reload_ms', label: '管理面重载等待', unit: 's', step: 0.5, effective: '下一次重载' },
  { key: 'shutdown_ms', label: '进程关闭等待', unit: 's', step: 1, effective: '下一次关闭' },
  { key: 'http_read_header_ms', label: 'HTTP 头读取超时', unit: 's', step: 0.5, effective: '下次管理面重载' },
  { key: 'auth_fail_delay_min_ms', label: '登录失败延迟下限', unit: 's', step: 0.5, effective: '下一次登录失败' },
  { key: 'auth_fail_delay_max_ms', label: '登录失败延迟上限', unit: 's', step: 0.5, effective: '下一次登录失败' }
]

const fixedLabels: Record<string, string> = {
  management_session_ttl_ms: '管理会话有效期',
  management_challenge_ttl_ms: '管理登录挑战有效期',
  management_pending_ttl_ms: '管理待确认登录有效期',
  auth_watch_poll_ms: 'auth.json 删除检测间隔'
}

const router = useRouter()
const { isMobile } = useMobile()

const checking = ref(true)
const authenticated = ref(false)
const loading = ref(false)
const saving = ref(false)
const error = ref('')

const state = ref<TimeoutSettingsState | null>(null)
const form = ref<Record<TimeoutSettingsKey, number>>(emptyForm())
const historyItems = ref<TimeoutSettingsHistoryItem[]>([])

const historyDialogVisible = ref(false)
const historyDetail = ref<TimeoutSettingsHistoryItem | null>(null)

const updatedAtText = computed(() => {
  const value = state.value?.updated_at
  if (!value) {
    return '-'
  }
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString()
})

const fixedItems = computed(() => {
  const fixed = state.value?.fixed || {}
  return Object.entries(fixed).map(([key, ms]) => ({
    key,
    label: fixedLabels[key] || key,
    value: formatDuration(ms)
  }))
})

function emptyForm(): Record<TimeoutSettingsKey, number> {
  const result = {} as Record<TimeoutSettingsKey, number>
  for (const field of fields) {
    result[field.key] = 0
  }
  return result
}

function formValue(key: TimeoutSettingsKey): number {
  return form.value[key]
}

function setFormValue(key: TimeoutSettingsKey, value: number | undefined) {
  form.value[key] = value ?? 0
}

function unitFactor(field: TimeoutField): number {
  return field.unit === 's' ? 1000 : 1
}

function toUnit(ms: number, field: TimeoutField): number {
  return Math.round((ms / unitFactor(field)) * 1000) / 1000
}

function toMilliseconds(value: number, field: TimeoutField): number {
  return Math.round(value * unitFactor(field))
}

function boundFor(field: TimeoutField): { min: number; max: number } {
  const bound = state.value?.bounds[field.key]
  if (!bound) {
    return { min: 0, max: Number.MAX_SAFE_INTEGER }
  }
  return { min: toUnit(bound.min, field), max: toUnit(bound.max, field) }
}

function defaultValueFor(field: TimeoutField): string {
  const value = state.value?.defaults[field.key]
  if (value === undefined) {
    return '-'
  }
  return `${toUnit(value, field)} ${field.unit}`
}

function rangeFor(field: TimeoutField): string {
  const bound = boundFor(field)
  return `${bound.min} - ${bound.max} ${field.unit}`
}

function formatDuration(ms: number): string {
  if (ms >= 60 * 60 * 1000 && ms % (60 * 60 * 1000) === 0) {
    return `${ms / (60 * 60 * 1000)} 小时`
  }
  if (ms >= 60 * 1000 && ms % (60 * 1000) === 0) {
    return `${ms / (60 * 1000)} 分钟`
  }
  if (ms >= 1000 && ms % 1000 === 0) {
    return `${ms / 1000} 秒`
  }
  return `${ms} ms`
}

function formatHistoryTime(value: string): string {
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString()
}

function buildValues(): TimeoutSettingsValues {
  const values = {} as TimeoutSettingsValues
  for (const field of fields) {
    values[field.key] = toMilliseconds(form.value[field.key], field)
  }
  return values
}

function applyState(next: TimeoutSettingsState) {
  state.value = next
  const nextForm = {} as Record<TimeoutSettingsKey, number>
  for (const field of fields) {
    nextForm[field.key] = toUnit(next.values[field.key], field)
  }
  form.value = nextForm
}

function validateForm(): string {
  for (const field of fields) {
    const bound = boundFor(field)
    const value = form.value[field.key]
    if (Number.isNaN(value) || value < bound.min || value > bound.max) {
      return `${field.label} 必须在 ${rangeFor(field)} 之间`
    }
  }

  const values = buildValues()
  if (values.tcp_work_acquire_wait_ms > values.control_write_ms) {
    return '工作连接等待不能大于控制面写超时'
  }
  if (values.udp_idle_sweep_ms > values.udp_idle_ms) {
    return 'UDP 空闲扫描间隔不能大于 UDP 会话空闲'
  }
  if (values.auth_fail_delay_max_ms < values.auth_fail_delay_min_ms) {
    return '登录失败延迟上限不能小于下限'
  }
  return ''
}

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

  const [stateResult, historyResult] = await Promise.all([
    timeoutSettingsApi.get(),
    timeoutSettingsApi.history()
  ])
  loading.value = false

  if (stateResult.error) {
    error.value = stateResult.error
    return
  }
  if (historyResult.error) {
    error.value = historyResult.error
    return
  }
  if (!stateResult.data) {
    error.value = '超时设置数据为空'
    return
  }

  applyState(stateResult.data)
  historyItems.value = historyResult.data?.items || []
}

async function handleSave() {
  const message = validateForm()
  if (message) {
    ElMessage.error(message)
    return
  }

  saving.value = true
  try {
    const result = await timeoutSettingsApi.update(buildValues())
    if (result.error || !result.data) {
      ElMessage.error(result.error || '保存失败')
      return
    }
    applyState(result.data)
    await refreshHistory()
    ElMessage.success('已保存')
  } finally {
    saving.value = false
  }
}

async function handleReset() {
  try {
    await ElMessageBox.confirm('确定恢复全部默认值吗？', '一键重置', {
      confirmButtonText: '重置',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }

  saving.value = true
  try {
    const result = await timeoutSettingsApi.reset()
    if (result.error || !result.data) {
      ElMessage.error(result.error || '重置失败')
      return
    }
    applyState(result.data)
    await refreshHistory()
    ElMessage.success('已重置')
  } finally {
    saving.value = false
  }
}

async function refreshHistory() {
  const result = await timeoutSettingsApi.history()
  if (result.error) {
    ElMessage.error(result.error)
    return
  }
  historyItems.value = result.data?.items || []
}

function showHistoryDetail(item: TimeoutSettingsHistoryItem) {
  historyDetail.value = item
  historyDialogVisible.value = true
}

function historySnapshotEntries(item: TimeoutSettingsHistoryItem): Array<{ label: string; value: string }> {
  return fields.map(field => ({
    label: field.label,
    value: `${toUnit(item.before[field.key], field)} ${field.unit}`
  }))
}

async function handleRestore(item: TimeoutSettingsHistoryItem) {
  try {
    await ElMessageBox.confirm(`确定恢复到 ${formatHistoryTime(item.created_at)} 的版本吗？`, '恢复历史版本', {
      confirmButtonText: '恢复',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }

  saving.value = true
  try {
    const result = await timeoutSettingsApi.restore(item.version)
    if (result.error || !result.data) {
      ElMessage.error(result.error || '恢复失败')
      return
    }
    applyState(result.data)
    await refreshHistory()
    ElMessage.success('已恢复')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-container
    v-loading="checking || loading"
    element-loading-text="加载超时设置..."
    direction="vertical"
    :class="['timeouts-view', { 'timeouts-view-mobile': isMobile }]"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="loadData">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated">
      <div class="toolbar">
        <span class="toolbar-meta">更新时间：{{ updatedAtText }}</span>
        <div class="toolbar-actions">
          <el-button :loading="saving" @click="handleReset">一键重置</el-button>
          <el-button type="primary" :loading="saving" @click="handleSave">保存</el-button>
        </div>
      </div>

      <template v-if="isMobile">
        <el-card v-for="field in fields" :key="field.key" class="timeout-card">
          <div class="timeout-card-header">
            <span class="timeout-label">{{ field.label }}</span>
            <el-input-number
              v-model="form[field.key]"
              :min="boundFor(field).min"
              :max="boundFor(field).max"
              :step="field.step"
              :precision="field.unit === 's' ? 2 : 0"
              size="small"
              controls-position="right"
            />
          </div>
          <div class="timeout-card-meta">单位：{{ field.unit }}</div>
          <div class="timeout-card-meta">范围：{{ rangeFor(field) }}</div>
          <div class="timeout-card-meta">默认：{{ defaultValueFor(field) }}</div>
          <div class="timeout-card-meta">生效：{{ field.effective }}</div>
        </el-card>
      </template>

      <el-table v-else :data="fields" size="small" class="timeout-table">
        <el-table-column prop="label" label="配置项" min-width="160" />
        <el-table-column label="当前值" width="180">
          <template #default="{ row }">
            <el-input-number
              :model-value="formValue(row.key)"
              :min="boundFor(row).min"
              :max="boundFor(row).max"
              :step="row.step"
              :precision="row.unit === 's' ? 2 : 0"
              size="small"
              controls-position="right"
              @update:model-value="(value: number | undefined) => setFormValue(row.key, value)"
            />
          </template>
        </el-table-column>
        <el-table-column prop="unit" label="单位" width="70" />
        <el-table-column label="范围" min-width="140">
          <template #default="{ row }">{{ rangeFor(row) }}</template>
        </el-table-column>
        <el-table-column label="默认值" min-width="110">
          <template #default="{ row }">{{ defaultValueFor(row) }}</template>
        </el-table-column>
        <el-table-column prop="effective" label="生效" min-width="140" />
      </el-table>

      <div class="section-title">固定项</div>
      <el-table :data="fixedItems" size="small" class="timeout-table fixed-table">
        <el-table-column prop="label" label="配置项" min-width="200" />
        <el-table-column prop="value" label="值" min-width="120" />
      </el-table>

      <div class="section-title">历史版本</div>
      <el-table v-if="!isMobile" :data="historyItems" size="small" class="timeout-table">
        <el-table-column label="时间" min-width="180">
          <template #default="{ row }">{{ formatHistoryTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="版本" min-width="140">
          <template #default="{ row }">{{ row.version }}</template>
        </el-table-column>
        <el-table-column label="修改前" min-width="140">
          <template #default="{ row }">
            <el-button link type="primary" @click="showHistoryDetail(row)">查看</el-button>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="120" fixed="right">
          <template #default="{ row }">
            <el-button size="small" :loading="saving" @click="handleRestore(row)">恢复</el-button>
          </template>
        </el-table-column>
        <template #empty>暂无历史版本</template>
      </el-table>

      <el-space v-else direction="vertical" fill size="small">
        <el-card v-for="item in historyItems" :key="item.version" class="history-card">
          <div class="history-time">{{ formatHistoryTime(item.created_at) }}</div>
          <div class="history-actions">
            <el-button size="small" @click="showHistoryDetail(item)">查看修改前</el-button>
            <el-button size="small" type="primary" :loading="saving" @click="handleRestore(item)">恢复</el-button>
          </div>
        </el-card>
        <el-empty v-if="historyItems.length === 0" description="暂无历史版本" :image-size="80" />
      </el-space>
    </template>

    <component
      :is="isMobile ? 'el-drawer' : 'el-dialog'"
      v-model="historyDialogVisible"
      title="修改前设置"
      :direction="isMobile ? 'btt' : undefined"
      :size="isMobile ? '70%' : undefined"
      :width="isMobile ? undefined : '460px'"
    >
      <el-table
        v-if="historyDetail"
        :data="historySnapshotEntries(historyDetail)"
        size="small"
      >
        <el-table-column prop="label" label="配置项" min-width="140" />
        <el-table-column prop="value" label="值" min-width="120" />
      </el-table>
    </component>
  </el-container>
</template>

<style scoped>
.timeouts-view {
  min-height: 100%;
}

.timeouts-view > * {
  flex-shrink: 0;
}

.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
  margin-bottom: var(--spacing-md);
}

.toolbar-meta {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.toolbar-actions {
  display: flex;
  gap: var(--spacing-xs);
}

.timeout-table {
  width: 100%;
}

.timeout-table :deep(.el-table__cell) {
  padding-top: 12px;
  padding-bottom: 12px;
}

.fixed-table :deep(.el-table__cell) {
  padding-top: 18px;
  padding-bottom: 18px;
}

.section-title {
  margin: var(--spacing-lg) 0 var(--spacing-sm);
  font-size: 14px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.timeout-card {
  margin-bottom: var(--spacing-sm);
}

.timeout-card-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
}

.timeout-label {
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.timeout-card-meta {
  margin-top: var(--spacing-xs);
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.history-card {
  width: 100%;
}

.history-time {
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.history-actions {
  display: flex;
  gap: var(--spacing-xs);
  margin-top: var(--spacing-sm);
}
</style>
