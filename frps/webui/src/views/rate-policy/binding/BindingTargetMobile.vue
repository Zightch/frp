<script setup lang="ts">
import type { TunnelBinding } from '@/api'

defineOptions({ name: 'BindingTargetMobile' })

defineProps<{
  tunnels: TunnelBinding[]
  operation: (tunnel: TunnelBinding) => string
}>()

const emit = defineEmits<{
  (event: 'remove', tunnelId: number): void
}>()
</script>

<template>
  <section class="binding-target">
    <div class="section-heading">
      <h3>当前策略目标集合</h3>
      <el-tag size="small" type="primary">{{ tunnels.length }} 条</el-tag>
    </div>

    <el-empty v-if="tunnels.length === 0" description="尚未添加隧道" :image-size="64" />
    <div v-else class="target-list">
      <el-card v-for="tunnel in tunnels" :key="tunnel.id" class="target-item" shadow="never">
        <div class="target-main">
          <div class="target-title">
            <strong>{{ tunnel.name }}</strong>
            <el-tag size="small">{{ tunnel.protocol.toUpperCase() }}</el-tag>
          </div>
          <span class="target-operation">{{ operation(tunnel) || '保持绑定' }}</span>
        </div>
        <el-button type="danger" plain size="small" class="remove-button" @click="emit('remove', tunnel.id)">
          移除
        </el-button>
      </el-card>
    </div>
  </section>
</template>

<style scoped>
.binding-target {
  margin-top: var(--spacing-lg);
  padding-top: var(--spacing-lg);
  border-top: 1px solid var(--el-border-color-lighter);
}

.section-heading,
.target-title {
  display: flex;
  align-items: center;
}

.section-heading {
  justify-content: space-between;
  gap: var(--spacing-sm);
  margin-bottom: var(--spacing-md);
}

.target-list {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--spacing-sm);
}

.target-item {
  min-width: 0;
}

.target-item :deep(.el-card__body) {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
  padding: var(--spacing-md);
}

.target-main {
  flex: 1;
  min-width: 0;
}

.target-title {
  gap: var(--spacing-sm);
  min-width: 0;
}

.target-title strong {
  min-width: 0;
  overflow-wrap: anywhere;
}

.target-operation {
  display: block;
  margin-top: var(--spacing-xs);
  overflow-wrap: anywhere;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.remove-button {
  flex: 0 0 auto;
  min-height: 40px;
  margin-left: 0;
}
</style>
