<script setup lang="ts">
import type { TunnelBinding } from '@/api'

defineOptions({ name: 'BindingSourceMobile' })

type BindableGroup = {
  id: number
  name: string
  tunnels: TunnelBinding[]
}

defineProps<{
  groups: BindableGroup[]
  selectedGroup: string
  selectedIds: number[]
  tunnels: TunnelBinding[]
  canSelect: (tunnel: TunnelBinding) => boolean
  previousPolicyName: (tunnelId: number) => string
}>()

const emit = defineEmits<{
  (event: 'update:selected-group', value: string): void
  (event: 'toggle', tunnelId: number, selected: boolean): void
  (event: 'migrate', tunnel: TunnelBinding): void
  (event: 'add'): void
  (event: 'clear'): void
}>()
</script>

<template>
  <section class="binding-source">
    <div class="section-heading">
      <h3>选择隧道</h3>
      <el-tag size="small" type="info">已选 {{ selectedIds.length }}</el-tag>
    </div>

    <el-select
      :model-value="selectedGroup"
      class="group-select"
      placeholder="选择分组"
      :disabled="groups.length === 0"
      @update:model-value="emit('update:selected-group', $event)"
    >
      <el-option v-for="group in groups" :key="group.id" :label="group.name" :value="group.name" />
    </el-select>

    <el-empty v-if="groups.length === 0" description="暂无可绑定隧道" :image-size="64" />
    <div v-else class="candidate-list">
      <el-card v-for="tunnel in tunnels" :key="tunnel.id" :class="['candidate', { 'is-disabled': !canSelect(tunnel) }]" shadow="never">
        <el-checkbox
          :model-value="selectedIds.includes(tunnel.id)"
          :disabled="!canSelect(tunnel)"
          @change="emit('toggle', tunnel.id, Boolean($event))"
        >
          <span class="candidate-name">{{ tunnel.name }}</span>
        </el-checkbox>
        <div class="candidate-meta">
          <el-tag size="small">{{ tunnel.protocol.toUpperCase() }}</el-tag>
          <span>端口 {{ tunnel.remote_start }}</span>
          <span v-if="previousPolicyName(tunnel.id)" class="migration-note">已在 {{ previousPolicyName(tunnel.id) }}</span>
        </div>
        <el-button
          v-if="previousPolicyName(tunnel.id)"
          type="warning"
          plain
          size="small"
          class="migrate-button"
          @click="emit('migrate', tunnel)"
        >
          迁移
        </el-button>
      </el-card>
    </div>

    <div class="source-actions">
      <el-button type="primary" :disabled="selectedIds.length === 0" @click="emit('add')">
        添加到目标 ({{ selectedIds.length }})
      </el-button>
      <el-button :disabled="selectedIds.length === 0" @click="emit('clear')">清空选择</el-button>
    </div>
  </section>
</template>

<style scoped>
.section-heading,
.candidate-meta,
.source-actions {
  display: flex;
  align-items: center;
}

.section-heading {
  justify-content: space-between;
  gap: var(--spacing-sm);
  margin-bottom: var(--spacing-md);
}

.group-select {
  width: 100%;
  margin-bottom: var(--spacing-md);
}

.group-select :deep(.el-select__wrapper) {
  min-height: 44px;
}

.candidate-list {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--spacing-sm);
}

.candidate {
  min-width: 0;
}

.candidate :deep(.el-card__body) {
  padding: var(--spacing-md);
}

.candidate.is-disabled {
  background: var(--el-fill-color-lighter);
}

.candidate :deep(.el-checkbox) {
  width: 100%;
  min-height: 32px;
  margin-right: 0;
}

.candidate :deep(.el-checkbox__label) {
  min-width: 0;
  overflow-wrap: anywhere;
  white-space: normal;
}

.candidate-name {
  color: var(--el-text-color-primary);
  font-weight: 600;
}

.candidate-meta {
  flex-wrap: wrap;
  gap: var(--spacing-sm);
  min-width: 0;
  margin-top: var(--spacing-xs);
  padding-left: 22px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.migration-note {
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--el-color-warning-dark-2);
}

.migrate-button {
  width: 100%;
  min-height: 40px;
  margin: var(--spacing-sm) 0 0;
}

.source-actions {
  flex-wrap: wrap;
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
}

.source-actions .el-button {
  flex: 1 1 160px;
  min-width: 0;
  min-height: 44px;
  margin-left: 0;
  white-space: normal;
}
</style>
