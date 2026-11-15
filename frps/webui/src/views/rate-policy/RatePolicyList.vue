<script setup lang="ts">
import { Plus } from '@element-plus/icons-vue'
import type { RatePolicy, RatePolicyMode, RatePolicyUnit } from '@/api'

defineOptions({ name: 'RatePolicyList' })

defineProps<{
  policies: RatePolicy[]
  loading: boolean
  selectedPolicyId: number | null
  modeFilter: 'all' | 'independent' | 'shared'
  formatRate: (value: number, unit: RatePolicyUnit) => string
  formatMode: (mode: RatePolicyMode) => string
  modeTagType: (mode: RatePolicyMode) => 'primary' | 'success'
}>()

const emit = defineEmits<{
  (event: 'update:mode-filter', value: 'all' | 'independent' | 'shared'): void
  (event: 'select', policy: RatePolicy): void
  (event: 'create'): void
}>()
</script>

<template>
  <section class="policy-list-section">
    <div class="section-heading">
      <h2>策略列表</h2>
      <el-button type="primary" :icon="Plus" @click="emit('create')">新建策略</el-button>
    </div>

    <el-radio-group
      :model-value="modeFilter"
      class="filter-group"
      @update:model-value="emit('update:mode-filter', $event as 'all' | 'independent' | 'shared')"
    >
      <el-radio-button value="all">全部</el-radio-button>
      <el-radio-button value="shared">共享</el-radio-button>
      <el-radio-button value="independent">独享</el-radio-button>
    </el-radio-group>

    <div v-loading="loading" class="list-loading">
      <el-empty v-if="policies.length === 0" description="暂无策略，请新建" :image-size="72" />
      <div v-else class="policy-list">
        <el-card
          v-for="policy in policies"
          :key="policy.id"
          :class="['policy-item', { 'is-selected': policy.id === selectedPolicyId }]"
          shadow="never"
          role="button"
          tabindex="0"
          @click="emit('select', policy)"
          @keydown.enter="emit('select', policy)"
          @keydown.space.prevent="emit('select', policy)"
        >
          <span class="policy-item-header">
            <span class="policy-name">{{ policy.name }}</span>
            <span class="policy-badges">
              <el-tag :type="modeTagType(policy.mode)" size="small">{{ formatMode(policy.mode) }}</el-tag>
              <el-tag v-if="policy.id === selectedPolicyId" type="info" size="small">当前</el-tag>
            </span>
          </span>
          <span class="policy-rates">
            <span><span class="meta-label" title="公网客户端 → 本地服务">下行</span><strong>{{ formatRate(policy.downlink_value, policy.downlink_unit) }}</strong></span>
            <span><span class="meta-label" title="本地服务 → 公网客户端">上行</span><strong>{{ formatRate(policy.uplink_value, policy.uplink_unit) }}</strong></span>
            <span><span class="meta-label">绑定</span><strong>{{ policy.tunnel_count }} 条</strong></span>
          </span>
        </el-card>
      </div>
    </div>
  </section>
</template>

<style scoped>
.policy-list-section {
  min-width: 0;
  padding: var(--spacing-base) 0;
  border-top: 1px solid var(--el-border-color-lighter);
}
.section-heading,
.policy-item-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--spacing-md);
}
.section-heading {
  margin-bottom: var(--spacing-md);
}
.section-heading h2 {
  margin: 0;
  font-size: 16px;
  line-height: 24px;
}
.filter-group {
  display: flex;
  width: 100%;
  margin-bottom: var(--spacing-md);
}
.filter-group :deep(.el-radio-button) {
  flex: 1;
}

.filter-group :deep(.el-radio-button__inner) {
  width: 100%;
  min-height: 40px;
  padding: var(--spacing-sm);
  line-height: 22px;
}

.list-loading {
  min-height: 96px;
}

.policy-list {
  display: flex;
  flex-direction: column;
  gap: var(--spacing-sm);
}

.policy-item {
  width: 100%;
  min-width: 0;
  padding: var(--spacing-md);
  cursor: pointer;
}

.policy-item :deep(.el-card__body) {
  padding: 0;
}

.policy-item.is-selected {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
  box-shadow: inset 3px 0 0 var(--el-color-primary);
}

.policy-name {
  min-width: 0;
  overflow-wrap: anywhere;
  font-weight: 600;
}

.policy-badges {
  display: inline-flex;
  flex: 0 0 auto;
  gap: var(--spacing-xs);
}

.policy-rates {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
}

.policy-rates > span {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.meta-label {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.policy-rates strong {
  overflow-wrap: anywhere;
  font-size: 13px;
  font-weight: 600;
}
</style>
