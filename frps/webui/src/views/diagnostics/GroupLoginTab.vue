<script setup lang="ts">
import type { DiagnosticsGroup } from '@/api'
import { formatDuration, formatRate } from './format'

const props = defineProps<{
  groups: DiagnosticsGroup[]
  loading: boolean
  nowMs: number
  isMobile: boolean
}>()

function loginDuration(group: DiagnosticsGroup): string {
  if (!group.online || group.connected_at_ms <= 0) {
    return '-'
  }
  const duration = props.nowMs - group.connected_at_ms
  if (duration <= 0) {
    return '00:00'
  }
  return formatDuration(duration)
}
</script>

<template>
  <div v-loading="loading" class="group-login">
    <el-table v-if="!isMobile" :data="groups" max-height="560" stripe class="group-table">
      <el-table-column prop="name" label="分组" min-width="140" />
      <el-table-column label="状态" width="90" align="center">
        <template #default="{ row }">
          <el-tag :type="row.online ? 'success' : 'info'" size="small">
            {{ row.online ? '在线' : '离线' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="登录时长" width="110" align="right">
        <template #default="{ row }">{{ loginDuration(row) }}</template>
      </el-table-column>
      <el-table-column prop="remote_addr" label="客户端地址" min-width="160" />
      <el-table-column prop="tunnel_count" label="隧道数" width="90" align="right" />
      <el-table-column prop="connection_count" label="连接数" width="90" align="right" />
      <el-table-column label="送入后端" width="130" align="right">
        <template #default="{ row }">{{ formatRate(row.to_backend_bps) }}</template>
      </el-table-column>
      <el-table-column label="送回客户端" width="130" align="right">
        <template #default="{ row }">{{ formatRate(row.to_client_bps) }}</template>
      </el-table-column>
    </el-table>

    <div v-else class="group-cards">
      <el-card v-for="group in groups" :key="group.group_id" class="group-card">
        <div class="group-card-header">
          <span class="group-card-name">{{ group.name }}</span>
          <el-tag :type="group.online ? 'success' : 'info'" size="small">
            {{ group.online ? '在线' : '离线' }}
          </el-tag>
        </div>
        <div class="group-card-row">
          <span class="group-card-label">登录时长</span>
          <span>{{ loginDuration(group) }}</span>
        </div>
        <div class="group-card-row">
          <span class="group-card-label">客户端地址</span>
          <span>{{ group.remote_addr || '-' }}</span>
        </div>
        <div class="group-card-row">
          <span class="group-card-label">隧道 / 连接</span>
          <span>{{ group.tunnel_count }} / {{ group.connection_count }}</span>
        </div>
        <div class="group-card-row">
          <span class="group-card-label">送入后端 / 送回客户端</span>
          <span>
            {{ formatRate(group.to_backend_bps) }} / {{ formatRate(group.to_client_bps) }}
          </span>
        </div>
      </el-card>
      <el-empty v-if="groups.length === 0" description="暂无分组" />
    </div>
  </div>
</template>

<style scoped>
.group-login {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.group-table {
  width: 100%;
}
.group-cards {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-base);
}
.group-card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: var(--spacing-sm);
}
.group-card-name {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.group-card-row {
  display: flex;
  justify-content: space-between;
  gap: var(--spacing-base);
  padding: var(--spacing-xs) 0;
  color: var(--el-text-color-primary);
}
.group-card-label {
  color: var(--el-text-color-secondary);
}
</style>
