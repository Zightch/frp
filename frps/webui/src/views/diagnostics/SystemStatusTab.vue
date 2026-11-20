<script setup lang="ts">
import { computed } from 'vue'
import type { DiagnosticsSystem } from '@/api'
import Sparkline from './Sparkline.vue'
import { formatBytes, formatRate } from './format'

const props = defineProps<{
  system: DiagnosticsSystem | null
  loading: boolean
  isMobile: boolean
}>()

const cpuPercent = computed(() => clampPercent(props.system?.cpu_percent ?? 0))
const memoryPercent = computed(() => clampPercent(props.system?.memory_percent ?? 0))
const cpuDisplay = computed(() => Math.round(cpuPercent.value))
const memoryDisplay = computed(() => Math.round(memoryPercent.value))

const cpuHistory = computed(() => (props.system?.history ?? []).map(item => item.cpu_percent))
const memoryHistory = computed(() => (props.system?.history ?? []).map(item => item.memory_percent))
const networkRxHistory = computed(() => (props.system?.history ?? []).map(item => item.network_rx_bps))
const networkTxHistory = computed(() => (props.system?.history ?? []).map(item => item.network_tx_bps))
const frpsToBackendHistory = computed(() =>
  (props.system?.history ?? []).map(item => item.frps_to_backend_bps)
)
const frpsToClientHistory = computed(() =>
  (props.system?.history ?? []).map(item => item.frps_to_client_bps)
)

function clampPercent(value: number): number {
  if (!Number.isFinite(value) || value <= 0) {
    return 0
  }
  return Math.min(value, 100)
}
</script>

<template>
  <div v-loading="loading" class="system-status">
    <el-row :gutter="16" class="metric-row">
      <el-col :xs="24" :md="12">
        <el-card class="metric-card">
          <div class="metric-donut">
            <el-progress type="circle" :percentage="cpuDisplay" :width="120" :show-text="false" />
          </div>
          <div class="metric-detail">
            <span class="metric-label">CPU</span>
            <span class="metric-value">{{ cpuDisplay }}%</span>
          </div>
          <Sparkline :series="[{ values: cpuHistory }]" />
        </el-card>
      </el-col>

      <el-col :xs="24" :md="12">
        <el-card class="metric-card">
          <div class="metric-donut">
            <el-progress type="circle" :percentage="memoryDisplay" :width="120" />
          </div>
          <div class="metric-detail">
            <span class="metric-label">内存</span>
            <span class="metric-value">
              已用：{{ formatBytes(system?.memory_used_bytes ?? 0) }} /
              总计：{{ formatBytes(system?.memory_total_bytes ?? 0) }}
            </span>
          </div>
          <Sparkline :series="[{ values: memoryHistory, color: 'var(--el-color-success)' }]" />
        </el-card>
      </el-col>
    </el-row>

    <el-card class="metric-card">
      <div class="metric-detail">
        <span class="metric-label">网络总吞吐</span>
        <span class="metric-value">
          接收：{{ formatRate(system?.network_rx_bps ?? 0) }}
          发送：{{ formatRate(system?.network_tx_bps ?? 0) }}
        </span>
      </div>
      <Sparkline
        :series="[
          { values: networkRxHistory, color: 'var(--el-color-primary)' },
          { values: networkTxHistory, color: 'var(--el-color-warning)' }
        ]"
      />
    </el-card>

    <el-card class="metric-card frps-card">
      <div class="metric-detail">
        <span class="metric-label">frps 吞吐</span>
        <span class="metric-value">
          送入后端：{{ formatRate(system?.frps_to_backend_bps ?? 0) }}
          送回客户端：{{ formatRate(system?.frps_to_client_bps ?? 0) }}
        </span>
      </div>
      <Sparkline
        :series="[
          { values: frpsToBackendHistory, color: 'var(--el-color-primary)' },
          { values: frpsToClientHistory, color: 'var(--el-color-warning)' }
        ]"
      />
    </el-card>

    <el-card class="interface-card">
      <el-table
        :data="system?.interfaces ?? []"
        :height="isMobile ? undefined : 420"
        stripe
        class="interface-table"
      >
        <el-table-column prop="name" label="网卡" />
        <el-table-column label="接收速率" width="120" align="right">
          <template #default="{ row }">{{ formatRate(row.rx_bps) }}</template>
        </el-table-column>
        <el-table-column label="发送速率" width="120" align="right">
          <template #default="{ row }">{{ formatRate(row.tx_bps) }}</template>
        </el-table-column>
        <el-table-column label="累计接收" width="120" align="right">
          <template #default="{ row }">{{ formatBytes(row.rx_bytes) }}</template>
        </el-table-column>
        <el-table-column label="累计发送" width="120" align="right">
          <template #default="{ row }">{{ formatBytes(row.tx_bytes) }}</template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<style scoped>
.system-status {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-base);
}
.metric-row {
  row-gap: var(--spacing-base);
}
.metric-card {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-sm);
}
.metric-donut {
  position: relative;
  display: flex;
  justify-content: center;
}
.metric-detail {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-xs);
}
.metric-label {
  color: var(--el-text-color-secondary);
}
.metric-value {
  color: var(--el-text-color-primary);
}
.interface-table {
  width: 100%;
}
</style>
