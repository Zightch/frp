<script setup lang="ts">
import { Delete, Edit, Key } from '@element-plus/icons-vue'
import type { ProxyGroup } from '@/api'

defineOptions({ name: 'GroupSummaryCard' })

defineProps<{ group: ProxyGroup }>()

const emit = defineEmits<{
  (event: 'rotate-key', group: ProxyGroup): void
  (event: 'edit', group: ProxyGroup): void
  (event: 'delete', group: ProxyGroup): void
}>()

function statusType(group: ProxyGroup): 'success' | 'info' | 'danger' {
  return group.status === '启用' ? 'success' : group.status === '禁用' ? 'info' : 'danger'
}
</script>

<template>
  <el-card class="group-summary-card" shadow="never">
    <div class="summary-title">
      <h2>{{ group.name }}</h2>
      <el-tag :type="statusType(group)">{{ group.status }}</el-tag>
    </div>

    <p
      v-if="group.status_reason && (group.status === '异常' || group.status === '冲突')"
      class="status-reason"
    >
      {{ group.status_reason }}
    </p>

    <el-descriptions :column="1" class="detail-list">
      <el-descriptions-item label="Client ID"><code>{{ group.client_id }}</code></el-descriptions-item>
      <el-descriptions-item label="生效 IP">{{ group.effective_ip }}</el-descriptions-item>
      <el-descriptions-item label="frpc TLS">
        <el-tag size="small" :type="group.control_transport_security === 'tls_required' ? 'success' : 'info'">
          {{ group.control_transport_security === 'tls_required' ? '启用' : '禁用' }}
        </el-tag>
      </el-descriptions-item>
    </el-descriptions>

    <div class="summary-actions">
      <el-button :icon="Key" @click="emit('rotate-key', group)">重置密钥</el-button>
      <el-button :icon="Edit" @click="emit('edit', group)">编辑</el-button>
      <el-button type="danger" plain :icon="Delete" @click="emit('delete', group)">删除</el-button>
    </div>
  </el-card>
</template>

<style scoped>
.group-summary-card {
  flex: 0 0 auto;
}

.group-summary-card :deep(.el-card__body) {
  padding: var(--spacing-md) var(--spacing-lg);
}

.summary-title,
.summary-actions {
  display: flex;
  align-items: center;
}

.summary-title {
  justify-content: space-between;
  gap: var(--spacing-sm);
}

.summary-title h2 {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 18px;
  line-height: 26px;
}

.status-reason {
  margin: var(--spacing-sm) 0 0;
  color: var(--el-color-danger);
  font-size: 13px;
  line-height: 20px;
  overflow-wrap: anywhere;
}

.detail-list {
  margin-top: var(--spacing-md);
}

.detail-list :deep(.el-descriptions__label),
.detail-list :deep(.el-descriptions__content) {
  overflow-wrap: anywhere;
}

.detail-list :deep(.el-descriptions__label) {
  width: 76px;
}

.summary-actions {
  flex-wrap: wrap;
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
}

.summary-actions .el-button {
  min-height: 40px;
  margin-left: 0;
}
</style>
