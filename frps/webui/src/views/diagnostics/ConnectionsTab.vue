<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type {
  DiagnosticsCapture,
  DiagnosticsConnection,
  DiagnosticsGroup,
  DiagnosticsGroupConnections
} from '@/api'
import { formatBytes, formatDateTime, formatDuration, formatPortSpan, formatRate } from './format'

const props = defineProps<{
  onlineGroups: DiagnosticsGroup[]
  selectedGroupId: number | null
  connections: DiagnosticsGroupConnections | null
  connectionsLoading: boolean
  captures: DiagnosticsCapture[]
  capturesLoading: boolean
  nowMs: number
  isMobile: boolean
}>()

type TagType = 'primary' | 'success' | 'info' | 'warning' | 'danger'

const emit = defineEmits<{
  (event: 'update:selectedGroupId', value: number | null): void
  (event: 'close-connection', connection: DiagnosticsConnection): void
  (event: 'start-capture', connection: DiagnosticsConnection): void
  (event: 'stop-capture', capture: DiagnosticsCapture): void
  (event: 'delete-capture', capture: DiagnosticsCapture): void
  (event: 'download-capture', capture: DiagnosticsCapture): void
}>()

const captureStatusLabel: Record<string, string> = {
  active: '抓包中',
  stopped: '已停止',
  interrupted: '已中断',
  failed: '失败'
}

const captureStatusType: Record<string, TagType> = {
  active: 'warning',
  stopped: 'success',
  interrupted: 'info',
  failed: 'danger'
}

const selectedTunnelId = ref<number | null>(null)
const tunnelOptions = computed(() => props.connections?.tunnels ?? [])
const visibleConnections = computed(() => {
  const items = props.connections?.connections ?? []
  if (!selectedTunnelId.value) {
    return items
  }
  return items.filter(item => item.tunnel_id === selectedTunnelId.value)
})
const hasConnections = computed(() => visibleConnections.value.length > 0)

watch(tunnelOptions, tunnels => {
  if (
    selectedTunnelId.value &&
    !tunnels.some(tunnel => tunnel.tunnel_id === selectedTunnelId.value)
  ) {
    selectedTunnelId.value = null
  }
})

const detailKey = ref<string | null>(null)
const detailVisible = computed({
  get: () => detailKey.value !== null,
  set: (value: boolean) => {
    if (!value) {
      detailKey.value = null
    }
  }
})
const detailConnection = computed(() => {
  if (!detailKey.value) {
    return null
  }
  return (props.connections?.connections ?? []).find(item => item.key === detailKey.value) ?? null
})

watch(detailConnection, value => {
  if (!value) {
    detailKey.value = null
  }
})

function handleGroupChange(value: number | null) {
  emit('update:selectedGroupId', value)
}

function openDetail(connection: DiagnosticsConnection) {
  detailKey.value = connection.key
}

function connectionDuration(openedAtMs: number): string {
  if (openedAtMs <= 0 || props.nowMs <= openedAtMs) {
    return '00:00'
  }
  return formatDuration(props.nowMs - openedAtMs)
}
</script>

<template>
  <div class="connections-tab">
    <div class="group-select-row">
      <span class="group-select-label">选择登录分组</span>
      <el-select
        :model-value="selectedGroupId"
        placeholder="选择登录分组"
        class="group-select"
        @update:model-value="handleGroupChange"
      >
        <el-option
          v-for="group in onlineGroups"
          :key="group.group_id"
          :label="group.name"
          :value="group.group_id"
        />
      </el-select>
    </div>

    <el-card v-loading="connectionsLoading" class="section-card">
      <template #header>
        <span class="section-title">隧道吞吐</span>
      </template>

      <el-table
        v-if="!isMobile"
        :data="connections?.tunnels ?? []"
        max-height="220"
        stripe
        class="section-table"
      >
        <el-table-column prop="name" label="隧道" min-width="140" />
        <el-table-column prop="protocol" label="协议" width="80" align="center" />
        <el-table-column label="远端端口" width="110" align="right">
          <template #default="{ row }">{{ formatPortSpan(row.remote_start, row.remote_end) }}</template>
        </el-table-column>
        <el-table-column prop="connection_count" label="连接数" width="90" align="right" />
        <el-table-column label="上行" width="120" align="right">
          <template #default="{ row }">{{ formatRate(row.to_backend_bps) }}</template>
        </el-table-column>
        <el-table-column label="下行" width="120" align="right">
          <template #default="{ row }">{{ formatRate(row.to_client_bps) }}</template>
        </el-table-column>
      </el-table>

      <div v-else class="mobile-list">
        <el-card
          v-for="tunnel in connections?.tunnels ?? []"
          :key="tunnel.tunnel_id"
          class="mobile-card"
        >
          <div class="mobile-card-header">
            <span class="mobile-card-name">{{ tunnel.name }}</span>
            <span class="mobile-card-meta">
              {{ tunnel.protocol }} {{ formatPortSpan(tunnel.remote_start, tunnel.remote_end) }}
            </span>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">连接数</span>
            <span>{{ tunnel.connection_count }}</span>
          </div>
          <div class="mobile-card-row">
            <span class="mobile-card-label">上行 / 下行</span>
            <span>{{ formatRate(tunnel.to_backend_bps) }} / {{ formatRate(tunnel.to_client_bps) }}</span>
          </div>
        </el-card>
        <el-empty v-if="(connections?.tunnels.length ?? 0) === 0" description="暂无隧道" />
      </div>
    </el-card>

    <el-row :gutter="16" class="side-by-side">
      <el-col :xs="24" :md="13">
        <el-card v-loading="connectionsLoading" class="section-card">
          <template #header>
            <div class="section-header">
              <span class="section-title">连接</span>
              <el-select
                v-model="selectedTunnelId"
                placeholder="全部隧道"
                size="small"
                clearable
                class="tunnel-select"
              >
                <el-option
                  v-for="tunnel in tunnelOptions"
                  :key="tunnel.tunnel_id"
                  :label="tunnel.name"
                  :value="tunnel.tunnel_id"
                />
              </el-select>
            </div>
          </template>

          <el-table
            v-if="!isMobile"
            :data="visibleConnections"
            max-height="360"
            stripe
            class="section-table"
          >
            <el-table-column prop="client_addr" label="客户端" min-width="150" fixed="left" />
            <el-table-column prop="connection_id" label="连接 ID" width="90" align="right" />
            <el-table-column label="已持续" width="100" align="right">
              <template #default="{ row }">{{ connectionDuration(row.opened_at_ms) }}</template>
            </el-table-column>
            <el-table-column label="上行" width="110" align="right">
              <template #default="{ row }">{{ formatRate(row.to_backend_bps) }}</template>
            </el-table-column>
            <el-table-column label="下行" width="110" align="right">
              <template #default="{ row }">{{ formatRate(row.to_client_bps) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="190" align="center" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openDetail(row)">
                  详情
                </el-button>
                <el-button link type="primary" size="small" @click="emit('start-capture', row)">
                  抓包
                </el-button>
                <el-button link type="danger" size="small" @click="emit('close-connection', row)">
                  断开
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <div v-else class="mobile-list">
            <el-card
              v-for="connection in visibleConnections"
              :key="connection.key"
              class="mobile-card"
            >
              <div class="mobile-card-header">
                <span class="mobile-card-name">#{{ connection.connection_id }}</span>
                <span class="mobile-card-meta">{{ connection.client_addr }}</span>
              </div>
              <div class="mobile-card-row">
                <span class="mobile-card-label">已持续</span>
                <span>{{ connectionDuration(connection.opened_at_ms) }}</span>
              </div>
              <div class="mobile-card-row">
                <span class="mobile-card-label">上行 / 下行</span>
                <span>{{ formatRate(connection.to_backend_bps) }} / {{ formatRate(connection.to_client_bps) }}</span>
              </div>
              <div class="mobile-card-actions">
                <el-button size="small" @click="openDetail(connection)">详情</el-button>
                <el-button size="small" @click="emit('start-capture', connection)">抓包</el-button>
                <el-button size="small" type="danger" @click="emit('close-connection', connection)">
                  断开
                </el-button>
              </div>
            </el-card>
            <el-empty v-if="!hasConnections" description="暂无连接" />
          </div>
        </el-card>
      </el-col>

      <el-col :xs="24" :md="11">
        <el-card v-loading="capturesLoading" class="section-card">
          <template #header>
            <span class="section-title">抓包记录</span>
          </template>

          <el-table
            v-if="!isMobile"
            :data="captures"
            max-height="360"
            stripe
            class="section-table"
          >
            <el-table-column prop="id" label="ID" width="70" align="right" />
            <el-table-column label="分组 / 隧道" min-width="130">
              <template #default="{ row }">{{ row.group_name }} / {{ row.tunnel_name }}</template>
            </el-table-column>
            <el-table-column prop="client_addr" label="客户端" min-width="130" />
            <el-table-column label="状态" width="90" align="center">
              <template #default="{ row }">
                <el-tag :type="captureStatusType[row.status] || 'info'" size="small">
                  {{ captureStatusLabel[row.status] || row.status }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column label="大小" width="90" align="right">
              <template #default="{ row }">{{ formatBytes(row.byte_count) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="130" align="center">
              <template #default="{ row }">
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
            <el-card v-for="capture in captures" :key="capture.id" class="mobile-card">
              <div class="mobile-card-header">
                <span class="mobile-card-name">#{{ capture.id }} {{ capture.tunnel_name }}</span>
                <el-tag :type="captureStatusType[capture.status] || 'info'" size="small">
                  {{ captureStatusLabel[capture.status] || capture.status }}
                </el-tag>
              </div>
              <div class="mobile-card-row">
                <span class="mobile-card-label">客户端</span>
                <span>{{ capture.client_addr }}</span>
              </div>
              <div class="mobile-card-row">
                <span class="mobile-card-label">大小</span>
                <span>{{ formatBytes(capture.byte_count) }}</span>
              </div>
              <div class="mobile-card-row">
                <span class="mobile-card-label">开始时间</span>
                <span>{{ formatDateTime(capture.started_at_ms) }}</span>
              </div>
              <div class="mobile-card-actions">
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
            <el-empty v-if="captures.length === 0" description="暂无抓包记录" />
          </div>
        </el-card>
      </el-col>
    </el-row>

    <el-drawer
      v-model="detailVisible"
      title="连接详情"
      direction="rtl"
      :size="isMobile ? '100%' : '420px'"
    >
      <el-descriptions v-if="detailConnection" :column="1" border>
        <el-descriptions-item label="公网客户端">
          {{ detailConnection.client_addr }}
        </el-descriptions-item>
        <el-descriptions-item label="内网目标">
          {{ detailConnection.target_addr }}
        </el-descriptions-item>
        <el-descriptions-item label="隧道">
          {{ detailConnection.tunnel_name }}
        </el-descriptions-item>
        <el-descriptions-item label="连接">
          {{ detailConnection.kind }} #{{ detailConnection.connection_id }}
        </el-descriptions-item>
        <el-descriptions-item label="已持续">
          {{ connectionDuration(detailConnection.opened_at_ms) }}
        </el-descriptions-item>
        <el-descriptions-item label="上行 / 下行">
          {{ formatRate(detailConnection.to_backend_bps) }} /
          {{ formatRate(detailConnection.to_client_bps) }}
        </el-descriptions-item>
        <el-descriptions-item label="送入后端">
          {{ formatBytes(detailConnection.bytes_to_backend) }}
        </el-descriptions-item>
        <el-descriptions-item label="送回客户端">
          {{ formatBytes(detailConnection.bytes_to_client) }}
        </el-descriptions-item>
      </el-descriptions>
    </el-drawer>
  </div>
</template>

<style scoped>
.connections-tab {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-base);
}
.group-select-row {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
}
.group-select-label {
  color: var(--el-text-color-secondary);
}
.group-select {
  width: 240px;
}
.side-by-side {
  row-gap: var(--spacing-base);
}
.section-card {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.section-title {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.section-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--spacing-sm);
}
.tunnel-select {
  width: 160px;
}
.section-table {
  width: 100%;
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
  margin-bottom: var(--spacing-sm);
}
.mobile-card-name {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.mobile-card-meta {
  color: var(--el-text-color-secondary);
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
</style>
