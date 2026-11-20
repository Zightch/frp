<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type {
  DiagnosticsCapture,
  DiagnosticsCaptureStatus,
  DiagnosticsGroup
} from '@/api'
import { formatBytes, formatDateTime } from './format'

type TagType = 'primary' | 'success' | 'info' | 'warning' | 'danger'

const props = defineProps<{
  captures: DiagnosticsCapture[]
  capturesLoading: boolean
  groups: DiagnosticsGroup[]
  isMobile: boolean
}>()

const emit = defineEmits<{
  (event: 'stop-capture', capture: DiagnosticsCapture): void
  (event: 'delete-capture', capture: DiagnosticsCapture): void
  (event: 'download-capture', capture: DiagnosticsCapture): void
}>()

const statusOptions: Array<{
  value: DiagnosticsCaptureStatus
  label: string
  type: TagType
}> = [
  { value: 'active', label: '抓包中', type: 'warning' },
  { value: 'stopped', label: '已停止', type: 'success' },
  { value: 'interrupted', label: '已中断', type: 'info' },
  { value: 'failed', label: '失败', type: 'danger' }
]

const captureStatusLabel = Object.fromEntries(
  statusOptions.map(option => [option.value, option.label])
) as Record<string, string>
const captureStatusType = Object.fromEntries(
  statusOptions.map(option => [option.value, option.type])
) as Record<string, TagType>

const groupFilter = ref<number | null>(null)
const statusFilter = ref<DiagnosticsCaptureStatus | ''>('')
const keyword = ref('')

const groupFilterModel = computed({
  get: () => groupFilter.value,
  set: (value: number | null | undefined) => {
    groupFilter.value = typeof value === 'number' ? value : null
  }
})

const statusFilterModel = computed({
  get: () => statusFilter.value,
  set: (value: DiagnosticsCaptureStatus | '' | undefined) => {
    statusFilter.value = value ?? ''
  }
})

const filteredCaptures = computed(() => {
  const term = keyword.value.trim().toLowerCase()
  return props.captures.filter(capture => {
    if (groupFilter.value !== null && capture.group_id !== groupFilter.value) {
      return false
    }
    if (statusFilter.value && capture.status !== statusFilter.value) {
      return false
    }
    if (!term) {
      return true
    }
    return [capture.group_name, capture.tunnel_name, capture.client_addr, capture.file_name].some(
      value => value.toLowerCase().includes(term)
    )
  })
})

const activeCount = computed(
  () => props.captures.filter(capture => capture.status === 'active').length
)

const detailID = ref<number | null>(null)
const detailVisible = computed({
  get: () => detailID.value !== null,
  set: (value: boolean) => {
    if (!value) {
      detailID.value = null
    }
  }
})
const detailCapture = computed(
  () => props.captures.find(capture => capture.id === detailID.value) ?? null
)

watch(detailCapture, value => {
  if (!value) {
    detailID.value = null
  }
})

function openDetail(capture: DiagnosticsCapture) {
  detailID.value = capture.id
}

function formatConnectionKind(kind: string): string {
  if (kind === 'tcp_stream') {
    return 'TCP 流'
  }
  if (kind === 'udp_session') {
    return 'UDP 会话'
  }
  return kind
}
</script>

<template>
  <div class="captures-tab">
    <div class="capture-toolbar">
      <el-select
        v-model="groupFilterModel"
        clearable
        placeholder="全部分组"
        class="filter-select"
      >
        <el-option
          v-for="group in groups"
          :key="group.group_id"
          :label="group.name"
          :value="group.group_id"
        />
      </el-select>

      <el-select
        v-model="statusFilterModel"
        clearable
        placeholder="全部状态"
        class="filter-select"
      >
        <el-option
          v-for="option in statusOptions"
          :key="option.value"
          :label="option.label"
          :value="option.value"
        />
      </el-select>

      <el-input
        v-model="keyword"
        clearable
        placeholder="搜索分组 / 隧道 / 客户端"
        class="search-input"
      />

      <span class="capture-summary">
        {{ filteredCaptures.length }} 条记录
        <template v-if="activeCount > 0"> · {{ activeCount }} 个进行中</template>
      </span>
    </div>

    <el-card v-loading="capturesLoading" class="capture-card">
      <el-table v-if="!isMobile" :data="filteredCaptures" stripe class="section-table">
        <el-table-column prop="id" label="ID" width="70" align="right" />
        <el-table-column label="分组 / 隧道" min-width="150">
          <template #default="{ row }">
            <span class="stack-cell">
              <span>{{ row.group_name }}</span>
              <span class="muted">{{ row.tunnel_name }}</span>
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="client_addr" label="客户端" min-width="150" />
        <el-table-column label="状态" width="90" align="center">
          <template #default="{ row }">
            <el-tag :type="captureStatusType[row.status] || 'info'" size="small">
              {{ captureStatusLabel[row.status] || row.status }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="packet_count" label="包数" width="90" align="right" />
        <el-table-column label="大小" width="100" align="right">
          <template #default="{ row }">{{ formatBytes(row.byte_count) }}</template>
        </el-table-column>
        <el-table-column label="开始时间" width="170">
          <template #default="{ row }">{{ formatDateTime(row.started_at_ms) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="200" align="center" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openDetail(row)">
              详情
            </el-button>
            <el-button
              v-if="row.status === 'active'"
              link
              type="primary"
              size="small"
              @click="emit('stop-capture', row)"
            >
              停止
            </el-button>
            <template v-else>
              <el-button link type="primary" size="small" @click="emit('download-capture', row)">
                下载
              </el-button>
              <el-button link type="danger" size="small" @click="emit('delete-capture', row)">
                删除
              </el-button>
            </template>
          </template>
        </el-table-column>
      </el-table>

      <div v-else class="mobile-list">
        <el-card v-for="capture in filteredCaptures" :key="capture.id" class="mobile-card">
          <div class="mobile-card-header">
            <span class="mobile-card-name">#{{ capture.id }} · {{ capture.tunnel_name }}</span>
            <el-tag :type="captureStatusType[capture.status] || 'info'" size="small">
              {{ captureStatusLabel[capture.status] || capture.status }}
            </el-tag>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">分组</span>
            <span>{{ capture.group_name }}</span>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">客户端</span>
            <span>{{ capture.client_addr }}</span>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">包数 / 大小</span>
            <span>{{ capture.packet_count }} / {{ formatBytes(capture.byte_count) }}</span>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">开始时间</span>
            <span>{{ formatDateTime(capture.started_at_ms) }}</span>
          </div>
          <div class="mobile-card-actions">
            <el-button size="small" @click="openDetail(capture)">详情</el-button>
            <el-button
              v-if="capture.status === 'active'"
              size="small"
              @click="emit('stop-capture', capture)"
            >
              停止
            </el-button>
            <template v-else>
              <el-button size="small" @click="emit('download-capture', capture)">下载</el-button>
              <el-button size="small" type="danger" @click="emit('delete-capture', capture)">
                删除
              </el-button>
            </template>
          </div>
        </el-card>
        <el-empty v-if="filteredCaptures.length === 0" description="暂无抓包记录" />
      </div>
    </el-card>

    <el-drawer
      v-model="detailVisible"
      title="抓包详情"
      direction="rtl"
      :size="isMobile ? '100%' : '460px'"
    >
      <el-descriptions v-if="detailCapture" :column="1" border>
        <el-descriptions-item label="ID">#{{ detailCapture.id }}</el-descriptions-item>
        <el-descriptions-item label="分组 / 隧道">
          {{ detailCapture.group_name }} / {{ detailCapture.tunnel_name }}
        </el-descriptions-item>
        <el-descriptions-item label="协议">{{ detailCapture.protocol }}</el-descriptions-item>
        <el-descriptions-item label="连接">
          {{ formatConnectionKind(detailCapture.connection_kind) }} #{{ detailCapture.connection_id }}
        </el-descriptions-item>
        <el-descriptions-item label="公网客户端">
          {{ detailCapture.client_addr }}
        </el-descriptions-item>
        <el-descriptions-item label="格式">{{ detailCapture.format }}</el-descriptions-item>
        <el-descriptions-item label="状态">
          <el-tag :type="captureStatusType[detailCapture.status] || 'info'" size="small">
            {{ captureStatusLabel[detailCapture.status] || detailCapture.status }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item label="包数">{{ detailCapture.packet_count }}</el-descriptions-item>
        <el-descriptions-item label="大小">
          {{ formatBytes(detailCapture.byte_count) }}
        </el-descriptions-item>
        <el-descriptions-item label="开始时间">
          {{ formatDateTime(detailCapture.started_at_ms) }}
        </el-descriptions-item>
        <el-descriptions-item label="结束时间">
          {{ formatDateTime(detailCapture.stopped_at_ms) }}
        </el-descriptions-item>
        <el-descriptions-item label="文件名">{{ detailCapture.file_name }}</el-descriptions-item>
        <el-descriptions-item v-if="detailCapture.error" label="错误">
          {{ detailCapture.error }}
        </el-descriptions-item>
      </el-descriptions>

      <template #footer>
        <div v-if="detailCapture" class="drawer-actions">
          <el-button
            v-if="detailCapture.status === 'active'"
            type="primary"
            @click="emit('stop-capture', detailCapture)"
          >
            停止
          </el-button>
          <template v-else>
            <el-button @click="emit('download-capture', detailCapture)">下载</el-button>
            <el-button type="danger" @click="emit('delete-capture', detailCapture)">删除</el-button>
          </template>
        </div>
      </template>
    </el-drawer>
  </div>
</template>

<style scoped>
.captures-tab {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-base);
}
.capture-toolbar {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
  flex-wrap: wrap;
}
.filter-select {
  width: 160px;
}
.search-input {
  width: 240px;
}
.capture-summary {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.capture-card {
  min-width: 0;
}
.section-table {
  width: 100%;
}
.stack-cell {
  display: flex;
  flex-direction: column;
  line-height: 1.4;
}
.muted {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.mobile-list {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-sm);
}
.mobile-card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--spacing-sm);
  margin-bottom: var(--spacing-sm);
}
.mobile-card-name {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.mobile-card-row {
  display: flex;
  justify-content: space-between;
  gap: var(--spacing-base);
  padding: var(--spacing-xs) 0;
}
.mobile-card-label {
  color: var(--el-text-color-secondary);
}
.mobile-card-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--spacing-sm);
  padding-top: var(--spacing-sm);
}
.drawer-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--spacing-sm);
}
</style>
