<script setup lang="ts">
import { Key, Plus, Refresh, Upload } from '@element-plus/icons-vue'
import type { CertificateAsset } from '@/api'
import CertificateAssetCard from './CertificateAssetCard.vue'

defineOptions({ name: 'CertificateAssetsMobile' })

defineProps<{
  assets: CertificateAsset[]
  loading: boolean
  filterAssetType: 'all' | 'certificate' | 'ca'
  filterSource: 'all' | 'upload' | 'generated'
  formatAssetType: (type: string) => string
  formatSource: (source: string) => string
  formatDate: (date?: string) => string
  getIssuerDisplayName: (asset: CertificateAsset) => string
  getStatusType: (asset: CertificateAsset) => 'success' | 'warning' | 'danger' | 'info'
  getStatusText: (asset: CertificateAsset) => string
}>()

const emit = defineEmits<{
  (event: 'refresh'): void
  (event: 'update:asset-type', value: 'all' | 'certificate' | 'ca'): void
  (event: 'update:source', value: 'all' | 'upload' | 'generated'): void
  (event: 'import'): void
  (event: 'generate'): void
  (event: 'detail', asset: CertificateAsset): void
  (event: 'edit', asset: CertificateAsset): void
  (event: 'download', asset: CertificateAsset): void
  (event: 'delete', asset: CertificateAsset): void
}>()
</script>

<template>
  <el-main class="mobile-content-main">
    <div class="mobile-page-header">
      <h1>证书资产</h1>
      <el-button circle :icon="Refresh" :loading="loading" aria-label="刷新" @click="emit('refresh')" />
    </div>

    <el-card class="filter-card" shadow="never">
      <div class="filter-row">
        <el-select
          :model-value="filterAssetType"
          aria-label="资产类型"
          class="filter-select"
          @update:model-value="emit('update:asset-type', $event as 'all' | 'certificate' | 'ca')"
        >
          <el-option label="全部类型" value="all" />
          <el-option label="证书" value="certificate" />
          <el-option label="CA" value="ca" />
        </el-select>
        <el-select
          :model-value="filterSource"
          aria-label="来源"
          class="filter-select"
          @update:model-value="emit('update:source', $event as 'all' | 'upload' | 'generated')"
        >
          <el-option label="全部来源" value="all" />
          <el-option label="上传" value="upload" />
          <el-option label="生成" value="generated" />
        </el-select>
      </div>
      <div class="primary-actions">
        <el-button type="primary" size="large" :icon="Upload" @click="emit('import')">导入资产</el-button>
        <el-button type="primary" plain size="large" :icon="Plus" @click="emit('generate')">生成资产</el-button>
      </div>
    </el-card>

    <div v-loading="loading" class="asset-list">
      <el-empty v-if="assets.length === 0 && !loading" description="暂无证书资产">
        <template #image><el-icon :size="56"><Key /></el-icon></template>
      </el-empty>
      <CertificateAssetCard
        v-for="asset in assets"
        :key="asset.id"
        :asset="asset"
        :format-asset-type="formatAssetType"
        :format-source="formatSource"
        :format-date="formatDate"
        :get-issuer-display-name="getIssuerDisplayName"
        :get-status-type="getStatusType"
        :get-status-text="getStatusText"
        @detail="emit('detail', $event)"
        @edit="emit('edit', $event)"
        @download="emit('download', $event)"
        @delete="emit('delete', $event)"
      />
    </div>
  </el-main>
</template>

<style scoped>
.mobile-content-main {
  display: flex;
  width: 100%;
  min-width: 0;
  flex-direction: column;
  gap: var(--spacing-md);
  overflow-x: hidden;
  overflow-y: auto;
  padding: var(--spacing-md);
}

.mobile-page-header,
.filter-row,
.primary-actions,
.asset-list {
  display: flex;
}

.mobile-page-header {
  align-items: center;
  justify-content: space-between;
  min-height: 44px;
  gap: var(--spacing-md);
}

.mobile-page-header h1 {
  margin: 0;
  font-size: 20px;
  line-height: 28px;
}

.mobile-page-header .el-button {
  width: 44px;
  height: 44px;
  margin: 0;
}

.filter-card :deep(.el-card__body) {
  padding: var(--spacing-md);
}

.filter-row,
.primary-actions {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--spacing-sm);
}

.filter-select {
  width: 100%;
  min-width: 0;
}

.primary-actions {
  margin-top: var(--spacing-md);
}

.primary-actions .el-button {
  min-width: 0;
  min-height: 44px;
  margin: 0;
  padding-inline: var(--spacing-sm);
}

.asset-list {
  min-width: 0;
  flex-direction: column;
  gap: var(--spacing-sm);
}
</style>
