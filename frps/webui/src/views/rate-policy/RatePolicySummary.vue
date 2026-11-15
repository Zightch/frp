<script setup lang="ts">
import { Delete, Edit } from '@element-plus/icons-vue'
import type { RatePolicy, RatePolicyMode, RatePolicyUnit } from '@/api'

defineOptions({ name: 'RatePolicySummary' })

defineProps<{
  policy: RatePolicy
  formatRate: (value: number, unit: RatePolicyUnit) => string
  formatMode: (mode: RatePolicyMode) => string
  modeTagType: (mode: RatePolicyMode) => 'primary' | 'success'
}>()

const emit = defineEmits<{
  (event: 'edit'): void
  (event: 'delete', policy: RatePolicy): void
}>()
</script>

<template>
  <section class="policy-summary-section">
    <div class="section-heading">
      <h2>{{ policy.name }}</h2>
      <el-tag :type="modeTagType(policy.mode)">{{ formatMode(policy.mode) }}</el-tag>
    </div>

    <div class="summary-grid">
      <div class="summary-item">
        <span title="公网客户端 → 本地服务">下行速率</span>
        <strong>{{ formatRate(policy.downlink_value, policy.downlink_unit) }}</strong>
      </div>
      <div class="summary-item">
        <span title="本地服务 → 公网客户端">上行速率</span>
        <strong>{{ formatRate(policy.uplink_value, policy.uplink_unit) }}</strong>
      </div>
    </div>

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

.section-heading,
.action-row {
  display: flex;
  align-items: center;
}

.section-heading {
  justify-content: space-between;
  gap: var(--spacing-md);
  min-width: 0;
  margin-bottom: var(--spacing-md);
}

.section-heading h2 {
  min-width: 0;
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 16px;
  line-height: 24px;
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--spacing-sm);
  margin-bottom: var(--spacing-md);
}

.summary-item {
  display: flex;
  min-height: 64px;
  min-width: 0;
  flex-direction: column;
  justify-content: center;
  padding: var(--spacing-sm) var(--spacing-md);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--radius-small);
  background: var(--el-fill-color-lighter);
}

.summary-item span {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.summary-item strong {
  overflow-wrap: anywhere;
  font-size: 13px;
  font-weight: 600;
}

.action-row {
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
