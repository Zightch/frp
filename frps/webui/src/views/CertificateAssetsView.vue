<script setup lang="ts">
import CertificateAssetsMobile from './certificate-assets/CertificateAssetsMobile.vue'
import { useCertificateAssetsView } from './certificate-assets/useCertificateAssetsView'

defineOptions({
  name: 'CertificateAssetsView'
})

const {
  checking,
  authenticated,
  error,
  loadData,
  isMobile,
  loading,
  filterAssetType,
  filterSource,
  filteredAssets,
  openImportDialog,
  openGenerateDialog,
  formatAssetType,
  formatSource,
  formatDate,
  getIssuerDisplayName,
  getStatusType,
  getStatusText,
  openDetailDrawer,
  openEditDialog,
  handleDelete,
  modalLayerComponent,
  modalLayerProps,
  importDialogVisible,
  importActiveTab,
  importUploadFormRef,
  importForm,
  importFormRules,
  handleImportTabChange,
  handleCrtUploadChange,
  uploadCrtFile,
  handleKeyUploadChange,
  uploadKeyFile,
  importSubmitting,
  submitImport,
  editDialogVisible,
  editFormRef,
  editForm,
  editFormRules,
  editSubmitting,
  submitEdit,
  generateDialogVisible,
  generateActiveTab,
  generateCaFormRef,
  generateCaForm,
  generateCaFormRules,
  generateKeyAlgorithmOptions,
  handleGenerateCaKeyAlgorithmChange,
  handleGenerateTabChange,
  isCustomGenerateKeyBitsAlgorithm,
  minimumRSAGenerateKeyBits,
  getGenerateKeyBitsOptions,
  generateCertFormRef,
  generateCertForm,
  generateCertFormRules,
  handleGenerateCertKeyAlgorithmChange,
  canIssueCAs,
  generateSubmitting,
  submitGenerate,
  detailDrawerVisible,
  detailDrawerDirection,
  detailDrawerSize,
  detailAsset,
  openDownloadDialog,
  downloadDialogVisible,
  downloadLoading,
  downloadOptions,
  downloadMode,
  handleDownloadModeChange,
  downloadAncestorId,
  buildDownloadTreeData,
  downloadTreeProps,
  handleDownloadTreeCheck,
  executeDownload,
  formatDownloadMode,
  handleMobileDetail,
  handleMobileEdit,
  handleMobileDownload,
  handleMobileDelete
} = useCertificateAssetsView()
</script>

<template>
  <el-container
    v-loading="checking"
    element-loading-text="检查认证状态..."
    direction="vertical"
    class="certificate-assets-view"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="loadData">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated">
      <template v-if="!isMobile">
        <div class="page-header">
          <el-row justify="space-between" align="middle">
            <h1>证书资产</h1>
            <el-button @click="loadData" :loading="loading">刷新</el-button>
          </el-row>
        </div>

        <el-main class="content-main">
          <el-card class="filter-card">
            <el-row :gutter="16" align="middle">
              <el-col :xs="24" :sm="12" :md="6">
                <el-select v-model="filterAssetType" placeholder="资产类型" size="small" clearable>
                  <el-option label="全部" value="all" />
                  <el-option label="证书" value="certificate" />
                  <el-option label="CA" value="ca" />
                </el-select>
              </el-col>
              <el-col :xs="24" :sm="12" :md="6">
                <el-select v-model="filterSource" placeholder="来源" size="small" clearable>
                  <el-option label="全部" value="all" />
                  <el-option label="上传" value="upload" />
                  <el-option label="生成" value="generated" />
                </el-select>
              </el-col>
              <el-col :xs="24" :sm="24" :md="12" class="filter-actions">
                <el-button type="primary" size="small" @click="openImportDialog">导入</el-button>
                <el-button type="primary" size="small" @click="openGenerateDialog">生成</el-button>
              </el-col>
            </el-row>
          </el-card>

          <el-card class="table-card">
            <el-empty v-if="filteredAssets.length === 0 && !loading" description="暂无证书资产">
              <template #image>
                <el-icon :size="64"><Key /></el-icon>
              </template>
            </el-empty>
            <el-table v-else :data="filteredAssets" stripe v-loading="loading">
              <el-table-column prop="name" label="名称" min-width="150" />
              <el-table-column label="备注" min-width="160">
                <template #default="{ row }">
                  {{ row.remark || '-' }}
                </template>
              </el-table-column>
              <el-table-column label="类型" width="80" align="center">
                <template #default="{ row }">
                  <el-tag size="small" :type="row.asset_type === 'ca' ? 'warning' : ''">
                    {{ formatAssetType(row.asset_type) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="来源" width="80" align="center">
                <template #default="{ row }">
                  <el-tag size="small" type="info">{{ formatSource(row.source) }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column label="颁发者" min-width="150">
                <template #default="{ row }">
                  {{ getIssuerDisplayName(row) }}
                </template>
              </el-table-column>
              <el-table-column label="有效期" width="120">
                <template #default="{ row }">
                  {{ formatDate(row.not_after) }}
                </template>
              </el-table-column>
              <el-table-column label="状态" width="100" align="center">
                <template #default="{ row }">
                  <el-tag size="small" :type="getStatusType(row)">
                    {{ getStatusText(row) }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="操作" width="190" align="center" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" size="small" @click="openDetailDrawer(row)">查看</el-button>
                  <el-button link type="primary" size="small" @click="openEditDialog(row)">编辑</el-button>
                  <el-button link type="danger" size="small" @click="handleDelete(row)">删除</el-button>
                </template>
              </el-table-column>
            </el-table>
          </el-card>
        </el-main>
      </template>

      <CertificateAssetsMobile
        v-else
        :assets="filteredAssets"
        :loading="loading"
        :filter-asset-type="filterAssetType"
        :filter-source="filterSource"
        :format-asset-type="formatAssetType"
        :format-source="formatSource"
        :format-date="formatDate"
        :get-issuer-display-name="getIssuerDisplayName"
        :get-status-type="getStatusType"
        :get-status-text="getStatusText"
        @refresh="loadData"
        @update:asset-type="filterAssetType = $event"
        @update:source="filterSource = $event"
        @import="openImportDialog"
        @generate="openGenerateDialog"
        @detail="handleMobileDetail($event)"
        @edit="handleMobileEdit($event)"
        @download="handleMobileDownload($event)"
        @delete="handleMobileDelete($event)"
      />
    </template>

    <!-- Import dialog -->
    <component
      :is="modalLayerComponent"
      :class="{ 'mobile-modal-drawer': isMobile }"
      v-model="importDialogVisible"
      title="导入证书/CA"
      :close-on-click-modal="false"
      v-bind="modalLayerProps"
    >
      <el-tabs v-model="importActiveTab" @tab-change="handleImportTabChange">
        <el-tab-pane label="上传文件" name="upload">
          <el-form
            :class="{ 'mobile-form': isMobile }"
            ref="importUploadFormRef"
            :model="importForm"
            :rules="importFormRules"
            :label-width="isMobile ? 'auto' : '80px'"
            :label-position="isMobile ? 'top' : 'right'"
          >
            <el-form-item label="名称" prop="name">
              <el-input v-model="importForm.name" placeholder="请输入名称" />
            </el-form-item>
            <el-form-item label="备注">
              <el-input v-model="importForm.remark" placeholder="可选备注" />
            </el-form-item>
            <el-form-item label="证书文件" prop="crt">
              <el-upload
                :auto-upload="false"
                :show-file-list="false"
                accept=".crt,.pem,.cer"
                :on-change="handleCrtUploadChange"
              >
                <el-space wrap size="small">
                  <el-button>
                    <el-icon><Upload /></el-icon>
                    选择证书
                  </el-button>
                  <el-text v-if="importForm.crt" size="small" type="info">
                    已选择: {{ uploadCrtFile?.name || '已粘贴内容' }}
                  </el-text>
                </el-space>
              </el-upload>
            </el-form-item>
            <el-form-item label="私钥文件">
              <el-upload
                :auto-upload="false"
                :show-file-list="false"
                accept=".key,.pem"
                :on-change="handleKeyUploadChange"
              >
                <el-space wrap size="small">
                  <el-button>
                    <el-icon><Upload /></el-icon>
                    选择私钥
                  </el-button>
                  <el-text v-if="importForm.key" size="small" type="info">
                    已选择: {{ uploadKeyFile?.name || '已粘贴内容' }}
                  </el-text>
                </el-space>
              </el-upload>
            </el-form-item>
          </el-form>
        </el-tab-pane>
        <el-tab-pane label="粘贴 PEM" name="paste">
          <el-form
            :class="{ 'mobile-form': isMobile }"
            ref="importPasteFormRef"
            :model="importForm"
            :rules="importFormRules"
            :label-width="isMobile ? 'auto' : '80px'"
            :label-position="isMobile ? 'top' : 'right'"
          >
            <el-form-item label="名称" prop="name">
              <el-input v-model="importForm.name" placeholder="请输入名称" />
            </el-form-item>
            <el-form-item label="备注">
              <el-input v-model="importForm.remark" placeholder="可选备注" />
            </el-form-item>
            <el-form-item label="证书内容" prop="crt">
              <el-input
                v-model="importForm.crt"
                type="textarea"
                :rows="6"
                placeholder="粘贴 PEM 格式证书内容"
              />
            </el-form-item>
            <el-form-item label="私钥内容">
              <el-input
                v-model="importForm.key"
                type="textarea"
                :rows="4"
                placeholder="粘贴 PEM 格式私钥内容（可选）"
              />
            </el-form-item>
          </el-form>
        </el-tab-pane>
      </el-tabs>
      <template #footer>
        <el-button @click="importDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="importSubmitting" @click="submitImport">导入</el-button>
      </template>
    </component>

    <!-- Edit dialog -->
    <component
      :is="modalLayerComponent"
      :class="{ 'mobile-modal-drawer': isMobile }"
      v-model="editDialogVisible"
      title="编辑资产"
      :close-on-click-modal="false"
      v-bind="modalLayerProps"
    >
      <el-form
        :class="{ 'mobile-form': isMobile }"
        ref="editFormRef"
        :model="editForm"
        :rules="editFormRules"
        :label-width="isMobile ? 'auto' : '80px'"
        :label-position="isMobile ? 'top' : 'right'"
      >
        <el-form-item label="名称" prop="name">
          <el-input v-model="editForm.name" placeholder="请输入名称" />
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="editForm.remark" placeholder="可选备注" />
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button @click="editDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="editSubmitting" @click="submitEdit">保存</el-button>
      </template>
    </component>

    <!-- Generate dialog -->
    <component
      :is="modalLayerComponent"
      :class="{ 'mobile-modal-drawer': isMobile }"
      v-model="generateDialogVisible"
      title="生成证书/CA"
      :close-on-click-modal="false"
      v-bind="modalLayerProps"
    >
      <el-tabs v-model="generateActiveTab" @tab-change="handleGenerateTabChange">
        <el-tab-pane label="生成 CA" name="ca">
          <el-form
            :class="{ 'mobile-form': isMobile }"
            ref="generateCaFormRef"
            :model="generateCaForm"
            :rules="generateCaFormRules"
            :label-width="isMobile ? 'auto' : '100px'"
            :label-position="isMobile ? 'top' : 'right'"
          >
            <el-form-item label="名称" prop="name">
              <el-input v-model="generateCaForm.name" placeholder="请输入名称" />
            </el-form-item>
            <el-form-item label="备注">
              <el-input v-model="generateCaForm.remark" placeholder="可选备注" />
            </el-form-item>
            <el-form-item label="上游 CA">
              <el-space direction="vertical" fill size="small" class="full-width">
                <el-select
                  v-model="generateCaForm.issuer_asset_id"
                  placeholder="留空则生成自签根 CA"
                  class="full-width"
                  clearable
                >
                  <el-option
                    v-for="ca in canIssueCAs"
                    :key="ca.id"
                    :label="ca.name"
                    :value="ca.id"
                  />
                </el-select>
                <el-text size="small" type="info">
                  选择上游 CA 将生成中间 CA，留空则生成自签根 CA
                </el-text>
              </el-space>
            </el-form-item>
            <el-form-item label="CN" prop="common_name">
              <el-input v-model="generateCaForm.common_name" placeholder="CA 的 CN 字段" />
            </el-form-item>
            <el-form-item label="密钥算法" prop="key_algorithm">
              <el-select
                v-model="generateCaForm.key_algorithm"
                class="full-width"
                @change="handleGenerateCaKeyAlgorithmChange"
              >
                <el-option
                  v-for="option in generateKeyAlgorithmOptions"
                  :key="option.value"
                  :label="option.label"
                  :value="option.value"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="密钥长度" prop="key_bits">
              <el-space direction="vertical" fill size="small" class="full-width">
                <el-input-number
                  v-if="isCustomGenerateKeyBitsAlgorithm(generateCaForm.key_algorithm)"
                  v-model="generateCaForm.key_bits"
                  class="full-width"
                  :min="minimumRSAGenerateKeyBits"
                  :step="8"
                  :step-strictly="true"
                />
                <el-select v-else v-model="generateCaForm.key_bits" class="full-width">
                  <el-option
                    v-for="option in getGenerateKeyBitsOptions(generateCaForm.key_algorithm)"
                    :key="`${generateCaForm.key_algorithm}-${option.value}`"
                    :label="option.label"
                    :value="option.value"
                  />
                </el-select>
                <el-text
                  v-if="isCustomGenerateKeyBitsAlgorithm(generateCaForm.key_algorithm)"
                  size="small"
                  type="info"
                >
                  RSA 密钥长度由管理员输入，必须是大于等于 {{ minimumRSAGenerateKeyBits }} 的 8 的倍数
                </el-text>
              </el-space>
            </el-form-item>
            <el-form-item label="有效期(天)" prop="validity_days">
              <el-input-number v-model="generateCaForm.validity_days" :min="1" :max="3650" />
            </el-form-item>
          </el-form>
        </el-tab-pane>
        <el-tab-pane label="生成证书" name="certificate">
          <el-form
            :class="{ 'mobile-form': isMobile }"
            ref="generateCertFormRef"
            :model="generateCertForm"
            :rules="generateCertFormRules"
            :label-width="isMobile ? 'auto' : '100px'"
            :label-position="isMobile ? 'top' : 'right'"
          >
            <el-form-item label="名称" prop="name">
              <el-input v-model="generateCertForm.name" placeholder="请输入名称" />
            </el-form-item>
            <el-form-item label="备注">
              <el-input v-model="generateCertForm.remark" placeholder="可选备注" />
            </el-form-item>
            <el-form-item label="签发 CA" prop="issuer_asset_id">
              <el-select v-model="generateCertForm.issuer_asset_id" placeholder="选择 CA" class="full-width">
                <el-option
                  v-for="ca in canIssueCAs"
                  :key="ca.id"
                  :label="ca.name"
                  :value="ca.id"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="CN" prop="common_name">
              <el-input v-model="generateCertForm.common_name" placeholder="证书的 CN 字段" />
            </el-form-item>
            <el-form-item label="密钥算法" prop="key_algorithm">
              <el-select
                v-model="generateCertForm.key_algorithm"
                class="full-width"
                @change="handleGenerateCertKeyAlgorithmChange"
              >
                <el-option
                  v-for="option in generateKeyAlgorithmOptions"
                  :key="option.value"
                  :label="option.label"
                  :value="option.value"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="密钥长度" prop="key_bits">
              <el-space direction="vertical" fill size="small" class="full-width">
                <el-input-number
                  v-if="isCustomGenerateKeyBitsAlgorithm(generateCertForm.key_algorithm)"
                  v-model="generateCertForm.key_bits"
                  class="full-width"
                  :min="minimumRSAGenerateKeyBits"
                  :step="8"
                  :step-strictly="true"
                />
                <el-select v-else v-model="generateCertForm.key_bits" class="full-width">
                  <el-option
                    v-for="option in getGenerateKeyBitsOptions(generateCertForm.key_algorithm)"
                    :key="`${generateCertForm.key_algorithm}-${option.value}`"
                    :label="option.label"
                    :value="option.value"
                  />
                </el-select>
                <el-text
                  v-if="isCustomGenerateKeyBitsAlgorithm(generateCertForm.key_algorithm)"
                  size="small"
                  type="info"
                >
                  RSA 密钥长度由管理员输入，必须是大于等于 {{ minimumRSAGenerateKeyBits }} 的 8 的倍数
                </el-text>
              </el-space>
            </el-form-item>
            <el-form-item label="SAN 域名">
              <el-input v-model="generateCertForm.dns_names" placeholder="多个域名用逗号分隔" />
            </el-form-item>
            <el-form-item label="SAN IP">
              <el-input v-model="generateCertForm.ip_addresses" placeholder="多个 IP 用逗号分隔" />
            </el-form-item>
            <el-form-item label="有效期(天)" prop="validity_days">
              <el-input-number v-model="generateCertForm.validity_days" :min="1" :max="3650" />
            </el-form-item>
          </el-form>
        </el-tab-pane>
      </el-tabs>
      <template #footer>
        <el-button @click="generateDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="generateSubmitting" @click="submitGenerate">生成</el-button>
      </template>
    </component>

    <!-- Detail drawer -->
    <el-drawer
      v-model="detailDrawerVisible"
      :class="{ 'mobile-modal-drawer': isMobile }"
      title="资产详情"
      :direction="detailDrawerDirection"
      :size="detailDrawerSize"
    >
      <template v-if="detailAsset">
        <el-descriptions :column="1" border>
          <el-descriptions-item label="名称">{{ detailAsset.name }}</el-descriptions-item>
          <el-descriptions-item label="类型">
            <el-tag size="small" :type="detailAsset.asset_type === 'ca' ? 'warning' : ''">
              {{ formatAssetType(detailAsset.asset_type) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="来源">
            <el-tag size="small" type="info">{{ formatSource(detailAsset.source) }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="备注">{{ detailAsset.remark || '-' }}</el-descriptions-item>
          <el-descriptions-item label="上游 CA">{{ detailAsset.issuer_name || '(无)' }}</el-descriptions-item>
          <el-descriptions-item label="创建时间">{{ detailAsset.created_at }}</el-descriptions-item>
          <el-descriptions-item label="更新时间">{{ detailAsset.updated_at }}</el-descriptions-item>
        </el-descriptions>

        <el-divider content-position="left">证书信息</el-divider>

        <el-descriptions :column="1" border>
          <el-descriptions-item label="Common Name">{{ detailAsset.common_name || '-' }}</el-descriptions-item>
          <el-descriptions-item label="Subject">
            <div class="mono-text">{{ detailAsset.subject || '-' }}</div>
          </el-descriptions-item>
          <el-descriptions-item label="Issuer">
            <div class="mono-text">{{ detailAsset.issuer || '-' }}</div>
          </el-descriptions-item>
          <el-descriptions-item label="序列号">
            <div class="mono-text">{{ detailAsset.serial_number || '-' }}</div>
          </el-descriptions-item>
          <el-descriptions-item label="有效期起始">{{ detailAsset.not_before || '-' }}</el-descriptions-item>
          <el-descriptions-item label="有效期结束">{{ detailAsset.not_after || '-' }}</el-descriptions-item>
          <el-descriptions-item label="状态">
            <el-tag size="small" :type="getStatusType(detailAsset)">
              {{ getStatusText(detailAsset) }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item label="SAN 域名">
            {{ detailAsset.dns_names?.length ? detailAsset.dns_names.join(', ') : '-' }}
          </el-descriptions-item>
          <el-descriptions-item label="SAN IP">
            {{ detailAsset.ip_addresses?.length ? detailAsset.ip_addresses.join(', ') : '-' }}
          </el-descriptions-item>
          <el-descriptions-item label="是否自签">
            {{ detailAsset.is_self_signed ? '是' : '否' }}
          </el-descriptions-item>
          <el-descriptions-item label="链长度">{{ detailAsset.chain_length }}</el-descriptions-item>
        </el-descriptions>

        <el-divider content-position="left">私钥信息</el-divider>

        <el-descriptions :column="1" border>
          <el-descriptions-item label="私钥状态">
            {{ detailAsset.key_present ? '已存储' : '未存储' }}
          </el-descriptions-item>
          <el-descriptions-item label="可签发">
            {{ detailAsset.can_issue ? '是' : '否' }}
          </el-descriptions-item>
        </el-descriptions>

        <div class="drawer-footer">
          <el-button @click="openEditDialog(detailAsset)">编辑</el-button>
          <el-button type="primary" @click="openDownloadDialog(detailAsset)">下载</el-button>
          <el-button type="danger" @click="handleDelete(detailAsset)">删除资产</el-button>
        </div>
      </template>
    </el-drawer>

    <!-- Download dialog -->
    <component
      :is="modalLayerComponent"
      :class="{ 'mobile-modal-drawer': isMobile }"
      v-model="downloadDialogVisible"
      title="下载证书"
      :close-on-click-modal="false"
      v-bind="modalLayerProps"
    >
      <el-form
        v-loading="downloadLoading"
        :class="{ 'mobile-form': isMobile }"
        :label-width="isMobile ? 'auto' : '80px'"
        :label-position="isMobile ? 'top' : 'right'"
      >
        <el-form-item label="下载模式">
          <el-radio-group v-model="downloadMode" @change="handleDownloadModeChange">
            <el-radio
              v-for="mode in downloadOptions?.modes || []"
              :key="mode.mode"
              :value="mode.mode"
            >
              {{ formatDownloadMode(mode.mode) }}
            </el-radio>
          </el-radio-group>
        </el-form-item>

        <el-form-item v-if="downloadMode === 'chain' && downloadOptions?.chain_items" label="目标祖先">
          <el-space direction="vertical" fill size="small" class="full-width">
            <el-select v-model="downloadAncestorId" placeholder="选择要下载到哪个祖先" class="full-width">
              <el-option
                v-for="item in downloadOptions.chain_items"
                :key="item.item.id"
                :label="`${item.item.name} (depth: ${item.depth})`"
                :value="item.item.id"
              />
            </el-select>
            <el-text size="small" type="info">
              选择祖先后，下载从当前资产到该祖先的完整证书链
            </el-text>
          </el-space>
        </el-form-item>

        <el-form-item v-if="downloadMode === 'tree' && downloadOptions?.tree_items" label="选择资产">
          <el-space direction="vertical" fill size="small" class="full-width">
            <el-tree
              :data="buildDownloadTreeData()"
              :props="downloadTreeProps"
              show-checkbox
              node-key="id"
              default-expand-all
              @check="handleDownloadTreeCheck"
            />
            <el-text size="small" type="info">
              勾选要下载的资产，将打包为 ZIP 文件
            </el-text>
          </el-space>
        </el-form-item>
      </el-form>

      <template #footer>
        <el-button @click="downloadDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="downloadLoading" @click="executeDownload">下载</el-button>
      </template>
    </component>
  </el-container>
</template>

<style scoped>
.certificate-assets-view {
  height: 100%;
}

.page-header {
  padding: 0;
}

.content-main {
  padding: var(--spacing-base) 0 0 0;
  flex: 1;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  gap: var(--spacing-base);
}

.filter-card {
  flex-shrink: 0;
}

.filter-card .el-select {
  width: 100%;
}

.filter-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--spacing-sm);
  justify-content: flex-end;
}

.table-card {
  flex: 1;
  overflow: hidden;
}

.table-card :deep(.el-card__body) {
  height: 100%;
  display: flex;
  flex-direction: column;
}

.table-card :deep(.el-table) {
  flex: 1;
}

.full-width {
  width: 100%;
}

.mono-text {
  font-family: monospace;
  word-break: break-all;
}

.drawer-footer {
  margin-top: var(--spacing-xl);
  padding-top: var(--spacing-base);
  border-top: 1px solid var(--el-border-color-lighter);
}

.mobile-modal-drawer :deep(.el-tabs__nav-wrap) {
  overflow-x: auto;
}

.mobile-modal-drawer :deep(.el-descriptions__cell) {
  overflow-wrap: anywhere;
  word-break: break-word;
}

.mobile-modal-drawer .drawer-footer {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--spacing-sm);
}

.mobile-modal-drawer .drawer-footer .el-button {
  min-width: 0;
  min-height: 44px;
  margin: 0;
}

.mobile-modal-drawer .drawer-footer .el-button:last-child {
  grid-column: 1 / -1;
}
</style>
