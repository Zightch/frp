<script setup lang="ts">
import { Plus, Refresh } from '@element-plus/icons-vue'
import type { ProxyGroup, Tunnel } from '@/api'
import GroupSelectionPanel from './GroupSelectionPanel.vue'
import GroupSummaryCard from './GroupSummaryCard.vue'
import TunnelCard from './TunnelCard.vue'

defineOptions({
  name: 'GroupConfigMobile'
})

defineProps<{
  groups: ProxyGroup[]
  selectedGroupId: number | null
  selectedGroup?: ProxyGroup
  filteredTunnels: Tunnel[]
  loading: boolean
  formatRemotePort: (tunnel: Tunnel) => string
  formatLocalAddr: (tunnel: Tunnel) => string
  supportsTLSForTunnel: (tunnel: Pick<Tunnel, 'protocol' | 'remote_type'>) => boolean
}>()

const emit = defineEmits<{
  (event: 'refresh'): void
  (event: 'select-group', value: number | null): void
  (event: 'create-group'): void
  (event: 'rotate-key', group: ProxyGroup): void
  (event: 'edit-group', group: ProxyGroup): void
  (event: 'delete-group', group: ProxyGroup): void
  (event: 'create-tunnel'): void
  (event: 'edit-tunnel', tunnel: Tunnel): void
  (event: 'delete-tunnel', tunnel: Tunnel): void
}>()

</script>

<template>
  <el-container direction="vertical" class="mobile-group-layout">
    <header class="mobile-page-header">
      <h1>分组配置</h1>
      <el-button
        circle
        :icon="Refresh"
        :loading="loading"
        title="刷新"
        aria-label="刷新"
        class="mobile-icon-button"
        @click="emit('refresh')"
      />
    </header>

    <GroupSelectionPanel
      :groups="groups"
      :selected-group-id="selectedGroupId"
      @select="emit('select-group', $event)"
      @create="emit('create-group')"
    />

    <template v-if="selectedGroup">
      <GroupSummaryCard
        :group="selectedGroup"
        @rotate-key="emit('rotate-key', $event)"
        @edit="emit('edit-group', $event)"
        @delete="emit('delete-group', $event)"
      />

      <section class="mobile-section mobile-tunnel-section">
        <div class="mobile-section-heading">
          <div>
            <h2>隧道</h2>
            <span class="mobile-section-subtitle">{{ filteredTunnels.length }} 条</span>
          </div>
          <el-button type="primary" :icon="Plus" @click="emit('create-tunnel')">
            新建隧道
          </el-button>
        </div>

        <el-empty v-if="filteredTunnels.length === 0" description="该分组暂无隧道" :image-size="72" />
          <div v-else class="mobile-tunnel-list">
            <TunnelCard
              v-for="tunnel in filteredTunnels"
              :key="tunnel.id"
              :tunnel="tunnel"
              :format-remote-port="formatRemotePort"
              :format-local-addr="formatLocalAddr"
              :tls-supported="supportsTLSForTunnel(tunnel)"
              @edit="emit('edit-tunnel', $event)"
              @delete="emit('delete-tunnel', $event)"
            />
          </div>
      </section>
    </template>
  </el-container>
</template>

<style scoped>
.mobile-group-layout {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--spacing-md);
  overflow-x: hidden;
  overflow-y: auto;
  padding-bottom: var(--spacing-xl);
}

.mobile-page-header,
.mobile-section-heading {
  display: flex;
  align-items: center;
}

.mobile-page-header,
.mobile-section-heading {
  justify-content: space-between;
  gap: var(--spacing-md);
}

.mobile-page-header {
  min-height: 52px;
}

.mobile-icon-button {
  min-width: 40px;
  min-height: 40px;
}

.mobile-page-header h1,
.mobile-section-heading h2 {
  margin: 0;
}

.mobile-page-header h1 {
  font-size: 20px;
  line-height: 28px;
}

.mobile-section-subtitle {
  display: block;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 20px;
}

.mobile-section {
  flex: 0 0 auto;
  padding: var(--spacing-base) 0;
  border-top: 1px solid var(--el-border-color-lighter);
}

.mobile-section-heading h2 {
  font-size: 16px;
  line-height: 24px;
}

.mobile-tunnel-section .mobile-section-heading {
  align-items: flex-start;
}

.mobile-tunnel-list {
  display: grid;
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
}

</style>
