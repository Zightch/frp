<script setup lang="ts">
import { Delete, Edit } from '@element-plus/icons-vue'
import type { RatePolicy } from '@/api'

defineOptions({ name: 'RatePolicySummary' })

defineProps<{
  policy: RatePolicy
}>()

const emit = defineEmits<{
  (event: 'edit'): void
  (event: 'delete', policy: RatePolicy): void
}>()
</script>

<template>
  <section class="policy-summary-section">
    <div class="action-row">
      <el-button :icon="Edit" @click="emit('edit')">编辑策略</el-button>
      <el-button type="danger" plain :icon="Delete" @click="emit('delete', policy)">删除策略</el-button>
    </div>
  </section>
</template>

<style scoped>
.policy-summary-section {
  min-width: 0;
  padding: var(--spacing-base) 0;
  border-top: 1px solid var(--el-border-color-lighter);
}

.action-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--spacing-sm);
}

.action-row .el-button {
  flex: 1 1 140px;
  min-width: 0;
  min-height: 44px;
  margin-left: 0;
}
</style>
