import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules, UploadProps } from 'element-plus'
import {
  authApi,
  certificateAssetsApi,
  type CertificateAsset,
  type CertificateAssetPastePayload,
  type CertificateAssetGeneratePayload,
  type CertificateAssetGenerateKeyAlgorithm,
  type CertificateAssetDownloadMode,
  type CertificateAssetDownloadOptions
} from '@/api'
import { useMobile } from '@/composables/useMobile'
import {
  createGenerateCaFormRules,
  createGenerateCertFormRules,
  generateKeyAlgorithmOptions,
  getGenerateKeyBitsOptions,
  isCustomGenerateKeyBitsAlgorithm,
  minimumRSAGenerateKeyBits,
  syncGenerateKeyBits
} from './generate-key-form'

export function useCertificateAssetsView() {
  const router = useRouter()
  const { isMobile } = useMobile()

  // Auth state
  const checking = ref(true)
  const initialized = ref(false)
  const authenticated = ref(false)

  // Data
  const assets = ref<CertificateAsset[]>([])
  const loading = ref(false)
  const error = ref('')

  // Filters
  const filterAssetType = ref<'all' | 'certificate' | 'ca'>('all')
  const filterSource = ref<'all' | 'upload' | 'generated'>('all')

  // Import dialog
  const importDialogVisible = ref(false)
  const importActiveTab = ref('upload')
  const importUploadFormRef = ref<FormInstance>()
  const importPasteFormRef = ref<FormInstance>()
  const importSubmitting = ref(false)
  const importForm = ref({
    name: '',
    remark: '',
    crt: '',
    key: ''
  })
  const importFormRules: FormRules = {
    name: [{ required: true, message: '请输入名称', trigger: 'blur' }],
    crt: [{ required: true, message: '请输入证书内容', trigger: 'blur' }]
  }

  // Upload files
  const uploadCrtFile = ref<File | null>(null)
  const uploadKeyFile = ref<File | null>(null)

  // Edit dialog
  const editDialogVisible = ref(false)
  const editFormRef = ref<FormInstance>()
  const editSubmitting = ref(false)
  const editingAssetId = ref<number | null>(null)
  const editForm = ref({
    name: '',
    remark: ''
  })
  const editFormRules: FormRules = {
    name: [{ required: true, message: '请输入名称', trigger: 'blur' }]
  }

  // Generate dialog
  const generateDialogVisible = ref(false)
  const generateActiveTab = ref('ca')
  const generateCaFormRef = ref<FormInstance>()
  const generateCertFormRef = ref<FormInstance>()
  const generateSubmitting = ref(false)
  const generateCaForm = ref({
    name: '',
    remark: '',
    issuer_asset_id: null as number | null,
    common_name: '',
    validity_days: 3650,
    key_algorithm: 'ecdsa' as CertificateAssetGenerateKeyAlgorithm,
    key_bits: 256
  })
  const generateCertForm = ref({
    name: '',
    remark: '',
    issuer_asset_id: null as number | null,
    common_name: '',
    validity_days: 365,
    dns_names: '',
    ip_addresses: '',
    key_algorithm: 'ecdsa' as CertificateAssetGenerateKeyAlgorithm,
    key_bits: 256
  })
  const generateCaFormRules = createGenerateCaFormRules(() => generateCaForm.value)
  const generateCertFormRules = createGenerateCertFormRules(() => generateCertForm.value)

  // Detail drawer
  const detailDrawerVisible = ref(false)
  const detailAsset = ref<CertificateAsset | null>(null)

  // Download dialog
  const downloadDialogVisible = ref(false)
  const downloadLoading = ref(false)
  const downloadOptions = ref<CertificateAssetDownloadOptions | null>(null)
  const downloadMode = ref<CertificateAssetDownloadMode>('single')
  const downloadAncestorId = ref<number | null>(null)
  const downloadSelectedAssetIds = ref<number[]>([])
  const downloadTreeProps = {
    children: 'children',
    label: 'name'
  }

  // Computed
  const filteredAssets = computed(() => {
    return assets.value.filter(item => {
      if (filterAssetType.value !== 'all' && item.asset_type !== filterAssetType.value) {
        return false
      }
      if (filterSource.value !== 'all' && item.source !== filterSource.value) {
        return false
      }
      return true
    })
  })

  const canIssueCAs = computed(() => {
    return assets.value.filter(item => item.asset_type === 'ca' && item.can_issue)
  })

  const modalLayerComponent = computed(() => (isMobile.value ? 'el-drawer' : 'el-dialog'))

  const modalLayerProps = computed(() => (
    isMobile.value
      ? { direction: 'btt', size: '92%' }
      : { width: '500px' }
  ))

  const detailDrawerDirection = computed(() => (isMobile.value ? 'btt' : 'rtl'))

  const detailDrawerSize = computed(() => (isMobile.value ? '92%' : '500px'))

  function getActiveImportForm(): FormInstance | undefined {
    return importActiveTab.value === 'upload'
      ? importUploadFormRef.value
      : importPasteFormRef.value
  }

  function clearImportValidation() {
    importUploadFormRef.value?.clearValidate()
    importPasteFormRef.value?.clearValidate()
  }

  function clearEditValidation() {
    editFormRef.value?.clearValidate()
  }

  function getActiveGenerateForm(): FormInstance | undefined {
    return generateActiveTab.value === 'ca'
      ? generateCaFormRef.value
      : generateCertFormRef.value
  }

  function clearGenerateValidation() {
    generateCaFormRef.value?.clearValidate()
    generateCertFormRef.value?.clearValidate()
  }

  function handleMobileDetail(asset: CertificateAsset) {
    openDetailDrawer(asset)
  }

  function handleMobileEdit(asset: CertificateAsset) {
    openEditDialog(asset)
  }

  function handleMobileDownload(asset: CertificateAsset) {
    void openDownloadDialog(asset)
  }

  function handleMobileDelete(asset: CertificateAsset) {
    void handleDelete(asset)
  }

  function handleGenerateCaKeyAlgorithmChange() {
    syncGenerateKeyBits(generateCaForm.value)
    generateCaFormRef.value?.clearValidate(['key_bits'])
  }

  function handleGenerateCertKeyAlgorithmChange() {
    syncGenerateKeyBits(generateCertForm.value)
    generateCertFormRef.value?.clearValidate(['key_bits'])
  }

  // Lifecycle
  onMounted(async () => {
    const authResult = await authApi.state()
    checking.value = false

    if (!authResult.data) {
      error.value = '无法检查认证状态'
      return
    }

    if (!authResult.data.initialized) {
      router.replace({ name: 'Init' })
      return
    }

    initialized.value = true

    if (!authResult.data.authenticated) {
      router.replace({ name: 'Login' })
      return
    }

    authenticated.value = true
    await loadData()
  })

  // Data loading
  async function loadData() {
    loading.value = true
    error.value = ''

    const assetsResult = await certificateAssetsApi.list()
    loading.value = false

    if (assetsResult.error) {
      error.value = assetsResult.error
      return
    }

    assets.value = assetsResult.data?.items || []
    if (detailAsset.value) {
      const refreshed = assets.value.find(item => item.id === detailAsset.value?.id) || null
      if (refreshed) {
        detailAsset.value = refreshed
      } else {
        detailAsset.value = null
        detailDrawerVisible.value = false
      }
    }
  }

  // Format helpers
  function formatAssetType(type: string): string {
    return type === 'ca' ? 'CA' : '证书'
  }

  function formatSource(source: string): string {
    return source === 'upload' ? '上传' : '生成'
  }

  function formatDate(dateStr?: string): string {
    if (!dateStr) return '-'
    return dateStr.split('T')[0]
  }

  function getStatus(asset: CertificateAsset): 'valid' | 'expiring' | 'expired' | 'not_yet_valid' | 'unknown' {
    if (!asset.not_before || !asset.not_after) return 'unknown'
    const now = new Date()
    const notBefore = new Date(asset.not_before)
    const notAfter = new Date(asset.not_after)

    if (now < notBefore) return 'not_yet_valid'
    if (now > notAfter) return 'expired'
    const weekLater = new Date(now.getTime() + 7 * 24 * 60 * 60 * 1000)
    if (notAfter < weekLater) return 'expiring'
    return 'valid'
  }

  function getStatusType(asset: CertificateAsset): 'success' | 'warning' | 'danger' | 'info' {
    const status = getStatus(asset)
    switch (status) {
      case 'valid': return 'success'
      case 'expiring': return 'warning'
      case 'expired': return 'danger'
      case 'not_yet_valid': return 'info'
      default: return 'info'
    }
  }

  function getStatusText(asset: CertificateAsset): string {
    const status = getStatus(asset)
    switch (status) {
      case 'valid': return '有效'
      case 'expiring': return '即将过期'
      case 'expired': return '已过期'
      case 'not_yet_valid': return '未生效'
      default: return '未知'
    }
  }

  function formatDownloadMode(mode: CertificateAssetDownloadMode): string {
    switch (mode) {
      case 'original': return '原始'
      case 'single': return '当前节点'
      case 'chain': return '证书链'
      case 'tree': return '子树'
      default: return mode
    }
  }

  // Import dialog
  function openImportDialog() {
    importActiveTab.value = 'upload'
    importForm.value = {
      name: '',
      remark: '',
      crt: '',
      key: ''
    }
    uploadCrtFile.value = null
    uploadKeyFile.value = null
    importDialogVisible.value = true
    nextTick(() => clearImportValidation())
  }

  function handleImportTabChange() {
    uploadCrtFile.value = null
    uploadKeyFile.value = null
    importForm.value.crt = ''
    importForm.value.key = ''
    nextTick(() => clearImportValidation())
  }

  const handleCrtUploadChange: UploadProps['onChange'] = (file) => {
    if (!file.raw) {
      return
    }
    uploadCrtFile.value = file.raw
    importForm.value.crt = file.raw.name
    importUploadFormRef.value?.clearValidate(['crt'])
  }

  const handleKeyUploadChange: UploadProps['onChange'] = (file) => {
    if (!file.raw) {
      return
    }
    uploadKeyFile.value = file.raw
    importForm.value.key = file.raw.name
  }

  async function submitImport() {
    const valid = await getActiveImportForm()?.validate().catch(() => false)
    if (!valid) return

    importSubmitting.value = true

    try {
      if (importActiveTab.value === 'upload') {
        if (!uploadCrtFile.value) {
          ElMessage.error('请选择证书文件')
          return
        }

        const formData = new FormData()
        formData.append('name', importForm.value.name)
        formData.append('remark', importForm.value.remark)
        formData.append('crt', uploadCrtFile.value, uploadCrtFile.value.name)
        if (uploadKeyFile.value) {
          formData.append('key', uploadKeyFile.value, uploadKeyFile.value.name)
        }

        const result = await certificateAssetsApi.upload(formData)
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('导入成功')
      } else {
        const payload: CertificateAssetPastePayload = {
          name: importForm.value.name,
          remark: importForm.value.remark,
          crt: importForm.value.crt,
          key: importForm.value.key || undefined
        }

        const result = await certificateAssetsApi.paste(payload)
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('导入成功')
      }

      importDialogVisible.value = false
      await loadData()
    } finally {
      importSubmitting.value = false
    }
  }

  // Edit dialog
  function openEditDialog(asset: CertificateAsset) {
    editingAssetId.value = asset.id
    editForm.value = {
      name: asset.name,
      remark: asset.remark || ''
    }
    editDialogVisible.value = true
    nextTick(() => clearEditValidation())
  }

  async function submitEdit() {
    const valid = await editFormRef.value?.validate().catch(() => false)
    if (!valid || !editingAssetId.value) return

    editSubmitting.value = true

    try {
      const result = await certificateAssetsApi.update(editingAssetId.value, {
        name: editForm.value.name,
        remark: editForm.value.remark || undefined
      })
      if (result.error) {
        ElMessage.error(result.error)
        return
      }

      ElMessage.success('资产更新成功')
      editDialogVisible.value = false
      await loadData()
    } finally {
      editSubmitting.value = false
    }
  }

  // Generate dialog
  function openGenerateDialog() {
    generateActiveTab.value = 'ca'
    generateCaForm.value = {
      name: '',
      remark: '',
      issuer_asset_id: null,
      common_name: '',
      validity_days: 3650,
      key_algorithm: 'ecdsa',
      key_bits: 256
    }
    generateCertForm.value = {
      name: '',
      remark: '',
      issuer_asset_id: null,
      common_name: '',
      validity_days: 365,
      dns_names: '',
      ip_addresses: '',
      key_algorithm: 'ecdsa',
      key_bits: 256
    }
    generateDialogVisible.value = true
    nextTick(() => clearGenerateValidation())
  }

  function handleGenerateTabChange() {
    nextTick(() => clearGenerateValidation())
  }

  async function submitGenerate() {
    const valid = await getActiveGenerateForm()?.validate().catch(() => false)
    if (!valid) return

    generateSubmitting.value = true

    try {
      if (generateActiveTab.value === 'ca') {
        const payload: CertificateAssetGeneratePayload = {
          name: generateCaForm.value.name,
          remark: generateCaForm.value.remark,
          asset_type: 'ca',
          issuer_asset_id: generateCaForm.value.issuer_asset_id || undefined,
          common_name: generateCaForm.value.common_name,
          validity_days: generateCaForm.value.validity_days,
          key_algorithm: generateCaForm.value.key_algorithm,
          key_bits: generateCaForm.value.key_bits
        }

        const result = await certificateAssetsApi.generate(payload)
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('CA 生成成功')
      } else {
        if (!generateCertForm.value.issuer_asset_id) {
          ElMessage.error('请选择签发 CA')
          return
        }

        const dnsNames = generateCertForm.value.dns_names
          ? generateCertForm.value.dns_names.split(',').map(s => s.trim()).filter(Boolean)
          : undefined
        const ipAddresses = generateCertForm.value.ip_addresses
          ? generateCertForm.value.ip_addresses.split(',').map(s => s.trim()).filter(Boolean)
          : undefined

        const payload: CertificateAssetGeneratePayload = {
          name: generateCertForm.value.name,
          remark: generateCertForm.value.remark,
          asset_type: 'certificate',
          issuer_asset_id: generateCertForm.value.issuer_asset_id,
          common_name: generateCertForm.value.common_name,
          validity_days: generateCertForm.value.validity_days,
          dns_names: dnsNames,
          ip_addresses: ipAddresses,
          key_algorithm: generateCertForm.value.key_algorithm,
          key_bits: generateCertForm.value.key_bits
        }

        const result = await certificateAssetsApi.generate(payload)
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('证书生成成功')
      }

      generateDialogVisible.value = false
      await loadData()
    } finally {
      generateSubmitting.value = false
    }
  }

  // Detail drawer
  function openDetailDrawer(asset: CertificateAsset) {
    detailAsset.value = asset
    detailDrawerVisible.value = true
  }

  function getIssuerDisplayName(asset: CertificateAsset): string {
    if (asset.is_self_signed) return '(自签)'
    if (asset.issuer_name) return asset.issuer_name
    if (asset.issuer) return asset.issuer
    return '(无)'
  }

  // Download
  async function openDownloadDialog(asset: CertificateAsset) {
    downloadLoading.value = true
    downloadDialogVisible.value = true

    const result = await certificateAssetsApi.getDownloadOptions(asset.id)
    downloadLoading.value = false

    if (result.error) {
      ElMessage.error(result.error)
      downloadDialogVisible.value = false
      return
    }

    downloadOptions.value = result.data || null

    // Reset to default mode
    const defaultMode = downloadOptions.value?.modes.find(m => m.default)?.mode || downloadOptions.value?.modes[0]?.mode
    downloadMode.value = defaultMode || 'single'
    downloadAncestorId.value = null
    downloadSelectedAssetIds.value = []
  }

  function handleDownloadModeChange() {
    downloadAncestorId.value = null
    downloadSelectedAssetIds.value = []
  }

  async function executeDownload() {
    if (!downloadOptions.value) return

    const targetId = downloadOptions.value.target.id
    const params: {
      mode: CertificateAssetDownloadMode
      ancestor_id?: number
      asset_ids?: number[]
    } = { mode: downloadMode.value }

    if (downloadMode.value === 'chain' && downloadAncestorId.value) {
      params.ancestor_id = downloadAncestorId.value
    }

    if (downloadMode.value === 'tree' && downloadSelectedAssetIds.value.length > 0) {
      params.asset_ids = downloadSelectedAssetIds.value
    }

    downloadLoading.value = true
    const result = await certificateAssetsApi.download(targetId, params)
    downloadLoading.value = false

    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('下载成功')
    downloadDialogVisible.value = false
  }

  function buildDownloadTreeData(): Array<{ id: number; name: string; children?: Array<{ id: number; name: string }> }> {
    if (!downloadOptions.value?.tree_items) return []

    const itemMap = new Map<number, { id: number; name: string; children: Array<{ id: number; name: string }> }>()
    downloadOptions.value.tree_items.forEach(item => {
      itemMap.set(item.item.id, { id: item.item.id, name: `${item.item.name} (${formatAssetType(item.item.asset_type)})`, children: [] })
    })

    const roots: Array<{ id: number; name: string; children: Array<{ id: number; name: string }> }> = []
    downloadOptions.value.tree_items.forEach(item => {
      const node = itemMap.get(item.item.id)!
      if (item.parent_asset_id) {
        const parent = itemMap.get(item.parent_asset_id)
        parent?.children.push(node)
      } else {
        roots.push(node)
      }
    })

    return roots
  }

  function handleDownloadTreeCheck(
    _data: unknown,
    checkedInfo: { checkedKeys: Array<number | string> }
  ) {
    downloadSelectedAssetIds.value = checkedInfo.checkedKeys.map(Number)
  }

  // Delete
  async function handleDelete(asset: CertificateAsset) {
    const impactResult = await certificateAssetsApi.getDeleteImpact(asset.id)
    if (impactResult.error) {
      ElMessage.error(impactResult.error)
      return
    }

    const impact = impactResult.data!
    let message = `确定删除"${asset.name}"吗？此操作不可恢复。`
    let cascade = false

    if (impact.requires_confirmation && impact.affected_items.length > 0) {
      const childList = impact.affected_items
        .map(item => `- ${item.item.name} (${formatAssetType(item.item.asset_type)})`)
        .join('\n')
      message = `删除该资产会同时影响以下证书资产：\n${childList}\n\n删除将同时删除以上资产，此操作不可恢复。\n确定继续删除吗？`
      cascade = true
    }

    try {
      await ElMessageBox.confirm(message, '删除确认', {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'el-button--danger'
      })
    } catch {
      return
    }

    const result = await certificateAssetsApi.delete(asset.id, cascade)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('已删除')
    if (detailDrawerVisible.value && detailAsset.value?.id === asset.id) {
      detailDrawerVisible.value = false
    }
    await loadData()
  }

  return {
    // state
    checking,
    initialized,
    authenticated,
    assets,
    loading,
    error,
    // filters
    filterAssetType,
    filterSource,
    filteredAssets,
    canIssueCAs,
    // layout helpers
    isMobile,
    modalLayerComponent,
    modalLayerProps,
    detailDrawerDirection,
    detailDrawerSize,
    // import
    importDialogVisible,
    importActiveTab,
    importUploadFormRef,
    importPasteFormRef,
    importSubmitting,
    importForm,
    importFormRules,
    uploadCrtFile,
    uploadKeyFile,
    handleImportTabChange,
    handleCrtUploadChange,
    handleKeyUploadChange,
    openImportDialog,
    submitImport,
    // edit
    editDialogVisible,
    editFormRef,
    editSubmitting,
    editForm,
    editFormRules,
    openEditDialog,
    submitEdit,
    // generate
    generateDialogVisible,
    generateActiveTab,
    generateCaFormRef,
    generateCertFormRef,
    generateSubmitting,
    generateCaForm,
    generateCertForm,
    generateCaFormRules,
    generateCertFormRules,
    generateKeyAlgorithmOptions,
    minimumRSAGenerateKeyBits,
    getGenerateKeyBitsOptions,
    isCustomGenerateKeyBitsAlgorithm,
    handleGenerateCaKeyAlgorithmChange,
    handleGenerateCertKeyAlgorithmChange,
    handleGenerateTabChange,
    openGenerateDialog,
    submitGenerate,
    // detail
    detailDrawerVisible,
    detailAsset,
    openDetailDrawer,
    // download
    downloadDialogVisible,
    downloadLoading,
    downloadOptions,
    downloadMode,
    downloadAncestorId,
    downloadSelectedAssetIds,
    downloadTreeProps,
    openDownloadDialog,
    handleDownloadModeChange,
    buildDownloadTreeData,
    handleDownloadTreeCheck,
    executeDownload,
    // format
    formatAssetType,
    formatSource,
    formatDate,
    getStatusType,
    getStatusText,
    getIssuerDisplayName,
    formatDownloadMode,
    // delete / mobile adapters
    handleDelete,
    handleMobileDetail,
    handleMobileEdit,
    handleMobileDownload,
    handleMobileDelete,
    // data loading
    loadData
  }
}
