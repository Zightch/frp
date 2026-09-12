<script setup lang="ts">
import { MoreFilled } from '@element-plus/icons-vue'
import type { CertificateAsset } from '@/api'

defineOptions({ name: 'CertificateAssetCard' })

const props = defineProps<{
  asset: CertificateAsset
  formatAssetType: (type: string) => string
  formatSource: (source: string) => string
  formatDate: (date?: string) => string
  getIssuerDisplayName: (asset: CertificateAsset) => string
  getStatusType: (asset: CertificateAsset) => 'success' | 'warning' | 'danger' | 'info'
  getStatusText: (asset: CertificateAsset) => string
}>()

const emit = defineEmits<{
  (event: 'detail', asset: CertificateAsset): void
  (event: 'edit', asset: CertificateAsset): void
  (event: 'download', asset: CertificateAsset): void
  (event: 'delete', asset: CertificateAsset): void
}>()

function handleCommand(command: string) {
  if (command === 'download') {
    emit('download', props.asset)
  } else if (command === 'delete') {
    emit('delete', props.asset)
  }
}
</script>

<template>
  <el-card class="asset-card" shadow="hover">
    <div class="card-header">
      <div class="title-wrap">
        <el-icon class="asset-icon"><Key /></el-icon>
        <div class="asset-title" :title="asset.name">{{ asset.name }}</div>
      </div>
      <el-tag size="small" :type="asset.asset_type === 'ca' ? 'warning' : ''">
        {{ formatAssetType(asset.asset_type) }}
      </el-tag>
    </div>

    <div class="asset-tags">
      <el-tag size="small" type="info">{{ formatSource(asset.source) }}</el-tag>
      <el-tag size="small" :type="getStatusType(asset)">{{ getStatusText(asset) }}</el-tag>
    </div>

    <div class="asset-meta">
      <div><span>颁发者</span><strong>{{ getIssuerDisplayName(asset) }}</strong></div>
      <div><span>有效期至</span><strong>{{ formatDate(asset.not_after) }}</strong></div>
      <div v-if="asset.remark" class="asset-remark"><span>备注</span><strong>{{ asset.remark }}</strong></div>
    </div>

    <div class="asset-actions">
      <el-button type="primary" plain @click="emit('detail', asset)">查看详情</el-button>
      <el-button type="primary" @click="emit('edit', asset)">编辑</el-button>
      <el-dropdown trigger="click" @command="handleCommand">
        <el-button aria-label="更多操作" :icon="MoreFilled" />
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item command="download">下载</el-dropdown-item>
            <el-dropdown-item command="delete" divided>删除资产</el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </div>
  </el-card>
</template>

<style scoped>
.asset-card {
  min-width: 0;
  overflow: hidden;
}
.asset-card :deep(.el-card__body) {
  min-width: 0;
  padding: var(--spacing-md);
}
.card-header,
.title-wrap,
.asset-tags,
.asset-actions {
  display: flex;
  align-items: center;
}
.card-header {
  min-width: 0;
  justify-content: space-between;
  gap: var(--spacing-sm);
}
.title-wrap {
  min-width: 0;
  flex: 1;
  gap: var(--spacing-sm);
}
.asset-icon {
  flex: 0 0 auto;
  color: var(--el-color-primary);
}
.asset-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 15px;
  font-weight: 600;
}

.asset-tags {
  flex-wrap: wrap;
  gap: var(--spacing-xs);
  margin-top: var(--spacing-sm);
}

.asset-meta {
  display: grid;
  gap: var(--spacing-xs);
  min-width: 0;
  margin-top: var(--spacing-md);
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.asset-meta > div {
  display: grid;
  grid-template-columns: 62px minmax(0, 1fr);
  gap: var(--spacing-sm);
  min-width: 0;
}

.asset-meta strong {
  min-width: 0;
  color: var(--el-text-color-regular);
  font-weight: 400;
  overflow-wrap: anywhere;
}

.asset-remark strong {
  white-space: pre-wrap;
}

.asset-actions {
  flex-wrap: wrap;
  gap: var(--spacing-sm);
  margin-top: var(--spacing-md);
  padding-top: var(--spacing-md);
  border-top: 1px solid var(--el-border-color-lighter);
}

.asset-actions .el-button {
  min-height: 44px;
  margin: 0;
}

.asset-actions > .el-button {
  flex: 1 1 100px;
  min-width: 0;
}

.asset-actions .el-dropdown {
  flex: 0 0 44px;
}

.asset-actions .el-dropdown > .el-button {
  width: 44px;
  padding: 0;
}
</style>
