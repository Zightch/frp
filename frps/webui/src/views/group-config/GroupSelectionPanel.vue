<script setup lang="ts">
import { Plus } from '@element-plus/icons-vue'
import type { ProxyGroup } from '@/api'

defineOptions({ name: 'GroupSelectionPanel' })

defineProps<{
  groups: ProxyGroup[]
  selectedGroupId: number | null
}>()

const emit = defineEmits<{
  (event: 'select', value: number | null): void
  (event: 'create'): void
}>()

function statusType(group: ProxyGroup): 'success' | 'info' | 'danger' {
  return group.status === '启用' ? 'success' : group.status === '禁用' ? 'info' : 'danger'
}
</script>

<template>
  <section class="group-selection-panel">
    <div class="panel-heading">
      <h2>当前分组</h2>
      <el-button type="primary" :icon="Plus" @click="emit('create')">新建分组</el-button>
    </div>

    <el-select
      v-if="groups.length > 0"
      :model-value="selectedGroupId"
      class="group-select"
      size="large"
      placeholder="选择分组"
      @update:model-value="emit('select', $event)"
    >
      <el-option v-for="group in groups" :key="group.id" :label="group.name" :value="group.id">
        <span class="group-option">
          <span>{{ group.name }}</span>
          <el-tag size="small" :type="statusType(group)">{{ group.status }}</el-tag>
        </span>
      </el-option>
    </el-select>
    <el-empty v-else description="暂无分组，请新建" :image-size="72" />
  </section>
</template>

<style scoped>
.group-selection-panel {
  flex: 0 0 auto;
  padding: var(--spacing-base) 0;
  border-top: 1px solid var(--el-border-color-lighter);
}

.panel-heading,
.group-option {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-md);
}

.panel-heading {
  margin-bottom: var(--spacing-sm);
}

.panel-heading h2 {
  margin: 0;
  font-size: 16px;
  line-height: 24px;
}

.group-select {
  width: 100%;
}

.group-option {
  width: 100%;
  gap: var(--spacing-sm);
}
</style>
