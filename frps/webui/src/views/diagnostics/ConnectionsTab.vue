<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type {
  DiagnosticsConnection,
  DiagnosticsGroup,
  DiagnosticsGroupConnections
} from '@/api'
import { formatBytes, formatDuration, formatPortSpan, formatRate } from './format'

const props = defineProps<{
  onlineGroups: DiagnosticsGroup[]
  selectedGroupId: number | null
  connections: DiagnosticsGroupConnections | null
  connectionsLoading: boolean
  nowMs: number
  isMobile: boolean
}>()

const emit = defineEmits<{
  (event: 'update:selectedGroupId', value: number | null): void
  (event: 'close-connection', connection: DiagnosticsConnection): void
  (event: 'start-capture', connection: DiagnosticsConnection): void
}>()

const selectedTunnelId = ref<number | null>(null)
const targetFilter = ref('')
const tunnels = computed(() => props.connections?.tunnels ?? [])
const allConnections = computed(() => props.connections?.connections ?? [])
const targetQuery = computed(() => targetFilter.value.trim().toLowerCase())
const visibleConnections = computed(() => {
  const query = targetQuery.value
  return allConnections.value.filter(item => {
    if (selectedTunnelId.value !== null && item.tunnel_id !== selectedTunnelId.value) {
      return false
    }
    return query === '' || item.target_addr.toLowerCase().includes(query)
  })
})
const selectedTunnel = computed(
  () => tunnels.value.find(tunnel => tunnel.tunnel_id === selectedTunnelId.value) ?? null
)
const totalToBackend = computed(() =>
  allConnections.value.reduce((sum, connection) => sum + connection.to_backend_bps, 0)
)
const totalToClient = computed(() =>
  allConnections.value.reduce((sum, connection) => sum + connection.to_client_bps, 0)
)

const mobileTunnel = computed({
  get: () => selectedTunnelId.value,
  set: (value: number | null | undefined) => {
    selectedTunnelId.value = typeof value === 'number' ? value : null
  }
})

watch(
  () => props.selectedGroupId,
  () => {
    selectedTunnelId.value = null
    targetFilter.value = ''
  }
)

watch(tunnels, list => {
  if (
    selectedTunnelId.value !== null &&
    !list.some(tunnel => tunnel.tunnel_id === selectedTunnelId.value)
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

function handleGroupChange(value: number | null | undefined) {
  emit('update:selectedGroupId', typeof value === 'number' ? value : null)
}

function selectTunnel(tunnelId: number | null) {
  selectedTunnelId.value = tunnelId
}

function openDetail(connection: DiagnosticsConnection) {
  detailKey.value = connection.key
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

function connectionDuration(openedAtMs: number): string {
  if (openedAtMs <= 0 || props.nowMs <= openedAtMs) {
    return '00:00'
  }
  return formatDuration(props.nowMs - openedAtMs)
}
</script>

<template>
  <div class="connections-tab">
    <div class="toolbar">
      <div class="group-picker">
        <span class="toolbar-label">登录分组</span>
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

      <div class="summary">
        <span><b>{{ tunnels.length }}</b> 条隧道</span>
        <span><b>{{ allConnections.length }}</b> 个连接</span>
        <span class="summary-to-backend">送入后端 {{ formatRate(totalToBackend) }}</span>
        <span class="summary-to-client">送回客户端 {{ formatRate(totalToClient) }}</span>
      </div>
    </div>

    <el-empty v-if="!selectedGroupId" description="暂无在线分组" />

    <div v-else :class="['workspace', { 'workspace-mobile': isMobile }]">
      <aside v-if="!isMobile" class="tunnel-rail">
        <button
          type="button"
          :class="['tunnel-item', { 'is-active': selectedTunnelId === null }]"
          @click="selectTunnel(null)"
        >
          <span class="tunnel-head">
            <span class="tunnel-name">全部隧道</span>
            <span class="tunnel-count">{{ allConnections.length }}</span>
          </span>
          <span class="tunnel-meta">送入 {{ formatRate(totalToBackend) }} · 送回 {{ formatRate(totalToClient) }}</span>
        </button>

        <button
          v-for="tunnel in tunnels"
          :key="tunnel.tunnel_id"
          type="button"
          :class="['tunnel-item', { 'is-active': selectedTunnelId === tunnel.tunnel_id }]"
          @click="selectTunnel(tunnel.tunnel_id)"
        >
          <span class="tunnel-head">
            <span class="tunnel-name">{{ tunnel.name }}</span>
            <span class="tunnel-count">{{ tunnel.connection_count }}</span>
          </span>
          <span class="tunnel-meta">
            {{ tunnel.protocol }} · {{ formatPortSpan(tunnel.remote_start, tunnel.remote_end) }}
          </span>
          <span class="tunnel-meta">
            送入 {{ formatRate(tunnel.to_backend_bps) }} · 送回 {{ formatRate(tunnel.to_client_bps) }}
          </span>
        </button>

        <el-empty v-if="tunnels.length === 0" description="暂无隧道" :image-size="60" />
      </aside>

      <el-card v-loading="connectionsLoading" class="connection-card">
        <template #header>
          <div class="section-header">
            <span class="section-title">{{ selectedTunnel?.name ?? '全部连接' }}</span>
            <div class="section-tools">
              <el-select
                v-if="isMobile"
                v-model="mobileTunnel"
                placeholder="全部隧道"
                size="small"
                clearable
                class="tunnel-select"
              >
                <el-option
                  v-for="tunnel in tunnels"
                  :key="tunnel.tunnel_id"
                  :label="tunnel.name"
                  :value="tunnel.tunnel_id"
                />
              </el-select>
              <el-input
                v-model="targetFilter"
                placeholder="按内网目标筛选"
                size="small"
                clearable
                class="target-filter"
              />
              <span class="section-meta">{{ visibleConnections.length }} 个连接</span>
            </div>
          </div>
        </template>

        <el-table v-if="!isMobile" :data="visibleConnections" stripe class="section-table">
          <el-table-column prop="client_addr" label="客户端" min-width="150" fixed="left" />
          <el-table-column prop="target_addr" label="内网目标" min-width="160" />
          <el-table-column
            v-if="selectedTunnelId === null"
            prop="tunnel_name"
            label="隧道"
            min-width="100"
          />
          <el-table-column prop="connection_id" label="连接 ID" width="90" align="right" />
          <el-table-column label="已持续" width="100" align="right">
            <template #default="{ row }">{{ connectionDuration(row.opened_at_ms) }}</template>
          </el-table-column>
          <el-table-column label="送入后端 / 送回客户端" min-width="170" align="right">
            <template #default="{ row }">
              <span class="rate-cell">
                <span>送入 {{ formatRate(row.to_backend_bps) }}</span>
                <span>送回 {{ formatRate(row.to_client_bps) }}</span>
              </span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="160" align="center" fixed="right">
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
              <span class="mobile-card-name">
                #{{ connection.connection_id }} · {{ connection.tunnel_name }}
              </span>
              <span class="mobile-card-meta">{{ connection.client_addr }}</span>
            </div>
            <div class="mobile-card-row">
              <span class="mobile-card-label">内网目标</span>
              <span>{{ connection.target_addr }}</span>
            </div>
            <div class="mobile-card-row">
              <span class="mobile-card-label">已持续</span>
              <span>{{ connectionDuration(connection.opened_at_ms) }}</span>
            </div>
            <div class="mobile-card-row">
              <span class="mobile-card-label">送入后端 / 送回客户端</span>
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
          <el-empty v-if="visibleConnections.length === 0" description="暂无连接" />
        </div>
      </el-card>
    </div>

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
          {{ formatConnectionKind(detailConnection.kind) }} #{{ detailConnection.connection_id }}
        </el-descriptions-item>
        <el-descriptions-item label="已持续">
          {{ connectionDuration(detailConnection.opened_at_ms) }}
        </el-descriptions-item>
        <el-descriptions-item label="送入 / 送回速率">
          {{ formatRate(detailConnection.to_backend_bps) }} /
          {{ formatRate(detailConnection.to_client_bps) }}
        </el-descriptions-item>
        <el-descriptions-item label="累计送入后端">
          {{ formatBytes(detailConnection.bytes_to_backend) }}
        </el-descriptions-item>
        <el-descriptions-item label="累计送回客户端">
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
.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-base);
  flex-wrap: wrap;
}
.group-picker {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
}
.toolbar-label {
  color: var(--el-text-color-secondary);
}
.group-select {
  width: 240px;
}
.summary {
  display: flex;
  align-items: center;
  gap: var(--spacing-base);
  flex-wrap: wrap;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.summary b {
  color: var(--el-text-color-primary);
  font-weight: 600;
}
.summary-to-backend {
  color: var(--el-color-primary);
}
.summary-to-client {
  color: var(--el-color-success);
}
.workspace {
  display: grid;
  grid-template-columns: 220px minmax(0, 1fr);
  gap: var(--spacing-base);
  align-items: start;
}
.workspace-mobile {
  grid-template-columns: minmax(0, 1fr);
}
.tunnel-rail {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-sm);
}
.tunnel-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
  padding: 10px 12px;
  text-align: left;
  font: inherit;
  color: inherit;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
  cursor: pointer;
  transition: border-color 0.15s, background-color 0.15s;
}
.tunnel-item:hover {
  border-color: var(--el-color-primary-light-5);
}
.tunnel-item.is-active {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}
.tunnel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
}
.tunnel-name {
  font-weight: 600;
  color: var(--el-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.tunnel-count {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.tunnel-meta {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.connection-card {
  min-width: 0;
}
.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-sm);
}
.section-title {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.section-tools {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
}
.target-filter {
  width: 200px;
}
.section-meta {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.tunnel-select {
  width: 160px;
}
.section-table {
  width: 100%;
}
.rate-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  line-height: 1.4;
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
