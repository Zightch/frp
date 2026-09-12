<script setup lang="ts">
import { Refresh } from '@element-plus/icons-vue'
import type { RatePolicy, RatePolicyMode, RatePolicyUnit, TunnelBinding } from '@/api'
import RatePolicyBindings from './RatePolicyBindings.vue'
import RatePolicyList from './RatePolicyList.vue'
import RatePolicySummary from './RatePolicySummary.vue'

defineOptions({ name: 'RatePolicyMobile' })

defineProps<{
  selectedPolicyId: number | null
  selectedPolicy?: RatePolicy
  filteredPolicies: RatePolicy[]
  modeFilter: 'all' | 'independent' | 'shared'
  boundTunnels: TunnelBinding[]
  loading: boolean
  bindingsLoading: boolean
  formatRate: (value: number, unit: RatePolicyUnit) => string
  formatMode: (mode: RatePolicyMode) => string
  modeTagType: (mode: RatePolicyMode) => 'primary' | 'success'
}>()

const emit = defineEmits<{
  (event: 'refresh'): void
  (event: 'update:mode-filter', value: 'all' | 'independent' | 'shared'): void
  (event: 'select-policy', policy: RatePolicy): void
  (event: 'create-policy'): void
  (event: 'edit-policy'): void
  (event: 'delete-policy', policy: RatePolicy): void
  (event: 'bind'): void
  (event: 'unbind', tunnel: TunnelBinding): void
}>()
</script>

<template>
  <div class="mobile-policy-layout">
    <header class="mobile-page-header">
      <h1>限速策略</h1>
      <el-button circle :icon="Refresh" :loading="loading" title="刷新" aria-label="刷新" class="icon-button" @click="emit('refresh')" />
    </header>

    <RatePolicyList
      :policies="filteredPolicies"
      :loading="loading"
      :selected-policy-id="selectedPolicyId"
      :mode-filter="modeFilter"
      :format-rate="formatRate"
      :format-mode="formatMode"
      :mode-tag-type="modeTagType"
      @update:mode-filter="emit('update:mode-filter', $event)"
      @select="emit('select-policy', $event)"
      @create="emit('create-policy')"
    />

    <RatePolicySummary
      v-if="selectedPolicy"
      :policy="selectedPolicy"
      :format-rate="formatRate"
      :format-mode="formatMode"
      :mode-tag-type="modeTagType"
      @edit="emit('edit-policy')"
      @delete="emit('delete-policy', $event)"
    />

    <RatePolicyBindings
      :selected-policy-id="selectedPolicyId"
      :selected-policy-name="selectedPolicy?.name"
      :bound-tunnels="boundTunnels"
      :bindings-loading="bindingsLoading"
      @bind="emit('bind')"
      @unbind="emit('unbind', $event)"
    />
  </div>
</template>

<style scoped>
.mobile-policy-layout {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow-x: hidden;
  overflow-y: auto;
  padding-bottom: max(var(--spacing-xl), env(safe-area-inset-bottom));
}

.mobile-page-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-height: 52px;
  gap: var(--spacing-md);
  padding-bottom: var(--spacing-md);
}

.mobile-page-header h1 {
  margin: 0;
  font-size: 20px;
  line-height: 28px;
}

.icon-button {
  width: 44px;
  height: 44px;
  flex: 0 0 44px;
}
</style>
