<script setup lang="ts">
import { Delete, Edit, Right } from '@element-plus/icons-vue'
import type { Tunnel } from '@/api'

defineOptions({ name: 'TunnelCard' })

const props = defineProps<{
  tunnel: Tunnel
  formatRemotePort: (tunnel: Tunnel) => string
  formatLocalAddr: (tunnel: Tunnel) => string
  tlsSupported: boolean
}>()

const emit = defineEmits<{
  (event: 'edit', tunnel: Tunnel): void
  (event: 'delete', tunnel: Tunnel): void
}>()

function statusType(status: string): 'success' | 'info' | 'danger' {
  return status === '启用' ? 'success' : status === '禁用' ? 'info' : 'danger'
}

const tlsEnabled = () => props.tlsSupported && (props.tunnel.listen_tls_mode !== 'off' || props.tunnel.backend_tls_mode !== 'off')
</script>

<template>
  <el-card class="tunnel-card" shadow="never">
    <div class="tunnel-heading">
      <strong>{{ tunnel.name }}</strong>
      <div class="tunnel-tags">
        <el-tag size="small">{{ tunnel.protocol.toUpperCase() }}</el-tag>
        <el-tag size="small" :type="statusType(tunnel.status)">{{ tunnel.status }}</el-tag>
      </div>
    </div>

    <p v-if="tunnel.status_reason" class="status-reason">{{ tunnel.status_reason }}</p>

    <div class="mapping">
      <span><small>远端</small><strong>{{ formatRemotePort(tunnel) }}</strong></span>
      <el-icon><Right /></el-icon>
      <span><small>本地</small><strong>{{ formatLocalAddr(tunnel) }}</strong></span>
    </div>

    <div class="tunnel-footer">
      <div class="tls-state">
        <span>TLS</span>
        <el-tag size="small" :type="tlsEnabled() ? 'success' : 'info'">
          {{ tlsEnabled() ? '启用' : '禁用' }}
        </el-tag>
      </div>
      <div class="item-actions">
        <el-button :icon="Edit" @click="emit('edit', tunnel)">编辑</el-button>
        <el-button type="danger" plain :icon="Delete" @click="emit('delete', tunnel)">删除</el-button>
      </div>
    </div>
  </el-card>
</template>

<style scoped>
.tunnel-card :deep(.el-card__body) {
  padding: var(--spacing-md);
}

.tunnel-heading,
.tunnel-footer,
.mapping,
.tls-state,
.item-actions {
  display: flex;
  align-items: center;
}

.tunnel-heading {
  justify-content: space-between;
  gap: var(--spacing-sm);
}

.tunnel-heading strong {
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: 15px;
  line-height: 22px;
}

.tunnel-tags {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 4px;
}

.status-reason {
  margin: var(--spacing-sm) 0 0;
  color: var(--el-color-danger);
  font-size: 13px;
  line-height: 20px;
  overflow-wrap: anywhere;
}

.mapping {
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
  padding: var(--spacing-sm) 0;
  border-top: 1px solid var(--el-border-color-lighter);
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.mapping > span {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: 2px;
}

.mapping small,
.tls-state > span {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.mapping strong {
  overflow-wrap: anywhere;
  font-size: 13px;
  line-height: 20px;
}

.tunnel-footer {
  justify-content: space-between;
  gap: var(--spacing-sm);
  margin-top: var(--spacing-sm);
}

.tls-state {
  gap: var(--spacing-xs);
}

.item-actions {
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--spacing-sm);
}

.item-actions .el-button {
  min-height: 40px;
  margin-left: 0;
}
</style>
