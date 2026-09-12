<script setup lang="ts">
import { Delete, Link } from '@element-plus/icons-vue'
import type { TunnelBinding } from '@/api'

defineOptions({ name: 'RatePolicyBindings' })

defineProps<{
  selectedPolicyId: number | null
  selectedPolicyName?: string
  boundTunnels: TunnelBinding[]
  bindingsLoading: boolean
}>()

const emit = defineEmits<{
  (event: 'bind'): void
  (event: 'unbind', tunnel: TunnelBinding): void
}>()
</script>

<template>
  <section class="bindings-section">
    <div class="section-heading">
      <div>
        <h2>绑定隧道</h2>
        <span v-if="selectedPolicyName" class="section-subtitle">{{ boundTunnels.length }} 条隧道</span>
      </div>
      <el-button
        v-if="selectedPolicyId"
        type="primary"
        plain
        :icon="Link"
        :disabled="bindingsLoading"
        @click="emit('bind')"
      >
        编辑绑定
      </el-button>
    </div>

    <el-empty v-if="!selectedPolicyId" description="请选择策略查看绑定隧道" :image-size="72" />
    <div v-else v-loading="bindingsLoading" class="bound-list">
      <el-empty v-if="!bindingsLoading && boundTunnels.length === 0" description="该策略暂无绑定隧道" :image-size="72" />
      <el-card v-for="tunnel in boundTunnels" :key="tunnel.id" class="tunnel-item" shadow="never">
        <div class="tunnel-main">
          <div class="tunnel-title-row">
            <strong>{{ tunnel.name }}</strong>
            <el-tag size="small">{{ tunnel.protocol.toUpperCase() }}</el-tag>
          </div>
          <span class="tunnel-meta">{{ tunnel.group_name }} · 远端端口 {{ tunnel.remote_start }}</span>
        </div>
        <el-button
          type="danger"
          plain
          :icon="Delete"
          aria-label="解绑隧道"
          title="解绑隧道"
          class="unbind-button"
          @click="emit('unbind', tunnel)"
        >
          解绑
        </el-button>
      </el-card>
    </div>
  </section>
</template>

<style scoped>
.bindings-section {
  min-width: 0;
  padding: var(--spacing-base) 0;
  border-top: 1px solid var(--el-border-color-lighter);
}

.section-heading,
.tunnel-title-row {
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
  margin: 0;
  font-size: 16px;
  line-height: 24px;
}

.section-subtitle,
.tunnel-meta {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.bound-list {
  display: flex;
  min-height: 96px;
  flex-direction: column;
  gap: var(--spacing-sm);
}

.tunnel-item {
  min-width: 0;
}

.tunnel-item :deep(.el-card__body) {
  display: flex;
  align-items: center;
  gap: var(--spacing-sm);
  padding: var(--spacing-md);
}

.tunnel-main {
  flex: 1;
  min-width: 0;
}

.tunnel-title-row {
  gap: var(--spacing-sm);
  min-width: 0;
}

.tunnel-title-row strong {
  min-width: 0;
  overflow-wrap: anywhere;
}

.tunnel-meta {
  display: block;
  margin-top: var(--spacing-xs);
  overflow-wrap: anywhere;
}

.unbind-button {
  flex: 0 0 auto;
  min-height: 44px;
  margin-left: 0;
}
</style>
