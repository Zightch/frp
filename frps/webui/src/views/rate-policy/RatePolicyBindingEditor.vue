<script setup lang="ts">
import { ElMessage, ElMessageBox } from 'element-plus'
import { computed, ref, watch } from 'vue'
import type { TunnelBinding } from '@/api'
import BindingEditorDesktop from './binding/BindingEditorDesktop.vue'
import BindingEditorMobile from './binding/BindingEditorMobile.vue'

defineOptions({
  name: 'RatePolicyBindingEditor'
})

type PolicyRef = {
  policy_id: number
  policy_name: string
}

type BindableGroup = {
  id: number
  name: string
  tunnels: TunnelBinding[]
}

const props = defineProps<{
  modelValue: boolean
  submitting: boolean
  isMobile: boolean
  policyId: number
  boundTunnels: TunnelBinding[]
  bindableTunnels: TunnelBinding[]
}>()

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'submit', tunnelIds: number[]): void
}>()

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value)
})

const bindTabActive = ref('')
const bindLeftSelected = ref<number[]>([])
const bindRightSelected = ref<number[]>([])
const bindCart = ref<TunnelBinding[]>([])
const originalBoundIds = ref(new Set<number>())
const originalOtherPolicyMap = ref(new Map<number, PolicyRef>())

const cartTunnelIds = computed(() => new Set(bindCart.value.map(tunnel => tunnel.id)))

const bindableGroups = computed<BindableGroup[]>(() => {
  const groupMap = new Map<number, BindableGroup>()
  for (const tunnel of props.bindableTunnels) {
    if (cartTunnelIds.value.has(tunnel.id)) {
      continue
    }

    if (!groupMap.has(tunnel.group_id)) {
      groupMap.set(tunnel.group_id, {
        id: tunnel.group_id,
        name: tunnel.group_name,
        tunnels: []
      })
    }

    groupMap.get(tunnel.group_id)!.tunnels.push(tunnel)
  }

  return Array.from(groupMap.values()).sort((left, right) => left.name.localeCompare(right.name))
})

const currentGroupTunnels = computed(() => {
  const group = bindableGroups.value.find(item => item.name === bindTabActive.value)
  return group?.tunnels ?? []
})

const shellProps = computed(() => props.isMobile
  ? {
      direction: 'btt',
      size: '96%',
      class: 'bind-drawer mobile-modal-drawer'
    }
  : {
      width: '1200px',
      class: 'bind-dialog'
    }
)

watch(
  () => [props.modelValue, props.policyId] as const,
  ([open]) => {
    if (!open) {
      return
    }
    initializeDialog()
  },
  { immediate: true }
)

watch(bindableGroups, (groups) => {
  if (groups.length === 0) {
    bindTabActive.value = ''
    return
  }
  if (!groups.some(group => group.name === bindTabActive.value)) {
    bindTabActive.value = groups[0].name
  }
})

function initializeDialog() {
  bindLeftSelected.value = []
  bindRightSelected.value = []
  bindCart.value = [...props.boundTunnels]
  originalBoundIds.value = new Set(props.boundTunnels.map(tunnel => tunnel.id))
  originalOtherPolicyMap.value = new Map()

  for (const tunnel of props.bindableTunnels) {
    if (tunnel.rate_policy_id && tunnel.rate_policy_id !== props.policyId && tunnel.rate_policy_name) {
      originalOtherPolicyMap.value.set(tunnel.id, {
        policy_id: tunnel.rate_policy_id,
        policy_name: tunnel.rate_policy_name
      })
    }
  }

  bindTabActive.value = bindableGroups.value[0]?.name ?? ''
}

function isOriginallyBound(tunnelId: number): boolean {
  return originalBoundIds.value.has(tunnelId)
}

function getOriginalOtherPolicy(tunnelId: number): PolicyRef | undefined {
  return originalOtherPolicyMap.value.get(tunnelId)
}

function getPreviousPolicyName(tunnelId: number): string {
  return getOriginalOtherPolicy(tunnelId)?.policy_name ?? ''
}

function getCartOperation(tunnel: TunnelBinding): string {
  if (isOriginallyBound(tunnel.id)) {
    return ''
  }

  const otherPolicy = getOriginalOtherPolicy(tunnel.id)
  if (otherPolicy) {
    return `从 ${otherPolicy.policy_name} 迁移`
  }

  return '新增'
}

function canSelectTunnel(tunnel: TunnelBinding): boolean {
  return !tunnel.rate_policy_id || tunnel.rate_policy_id === props.policyId
}

function handleMobileAddToCart() {
  if (bindLeftSelected.value.length === 0) {
    return
  }

  const toAdd = props.bindableTunnels.filter(tunnel =>
    bindLeftSelected.value.includes(tunnel.id) &&
    canSelectTunnel(tunnel) &&
    !cartTunnelIds.value.has(tunnel.id)
  )
  bindCart.value.push(...toAdd)
  clearLeftSelection()
}

function handleMigrateTunnel(tunnel: TunnelBinding) {
  if (cartTunnelIds.value.has(tunnel.id)) {
    return
  }
  bindCart.value.push(tunnel)
  bindLeftSelected.value = bindLeftSelected.value.filter(id => id !== tunnel.id)
}

function toggleMobileTunnelSelection(tunnelId: number, selected: boolean) {
  if (selected) {
    if (!bindLeftSelected.value.includes(tunnelId)) {
      bindLeftSelected.value = [...bindLeftSelected.value, tunnelId]
    }
    return
  }
  bindLeftSelected.value = bindLeftSelected.value.filter(id => id !== tunnelId)
}

function handleRemoveFromCart(tunnelId: number) {
  bindCart.value = bindCart.value.filter(tunnel => tunnel.id !== tunnelId)
  bindRightSelected.value = bindRightSelected.value.filter(id => id !== tunnelId)
}

function handleDesktopAdd() {
  const toAdd = currentGroupTunnels.value.filter(tunnel =>
    bindLeftSelected.value.includes(tunnel.id) && !cartTunnelIds.value.has(tunnel.id)
  )
  bindCart.value.push(...toAdd)
  bindLeftSelected.value = []
}

function clearDesktopRightSelection() {
  bindRightSelected.value = []
}

function handleRemoveSelectedFromCart() {
  bindCart.value = bindCart.value.filter(tunnel => !bindRightSelected.value.includes(tunnel.id))
  clearDesktopRightSelection()
}

function clearLeftSelection() {
  bindLeftSelected.value = []
}

function handleSubmit() {
  const cartIds = new Set(bindCart.value.map(tunnel => tunnel.id))
  const hasChanges =
    bindCart.value.length !== originalBoundIds.value.size ||
    bindCart.value.some(tunnel => !originalBoundIds.value.has(tunnel.id)) ||
    [...originalBoundIds.value].some(id => !cartIds.has(id))

  if (!hasChanges) {
    ElMessage.info('绑定未发生变化')
    visible.value = false
    return
  }

  const migratedCount = bindCart.value.filter(tunnel =>
    !isOriginallyBound(tunnel.id) && getOriginalOtherPolicy(tunnel.id)
  ).length
  const removedCount = [...originalBoundIds.value].filter(id => !cartIds.has(id)).length

  const confirmSubmit = async () => {
    if (migratedCount === 0 && removedCount === 0) {
      emit('submit', bindCart.value.map(tunnel => tunnel.id))
      return
    }

    const messages: string[] = []
    if (migratedCount > 0) {
      messages.push(`迁移 ${migratedCount} 条隧道`)
    }
    if (removedCount > 0) {
      messages.push(`解绑 ${removedCount} 条隧道`)
    }

    try {
      await ElMessageBox.confirm(
        `本次操作将${messages.join('，')}，是否继续？`,
        '确认绑定',
        { type: 'warning' }
      )
    } catch {
      return
    }

    emit('submit', bindCart.value.map(tunnel => tunnel.id))
  }

  void confirmSubmit()
}
</script>

<template>
  <component
    :is="isMobile ? 'el-drawer' : 'el-dialog'"
    v-model="visible"
    title="编辑绑定"
    :close-on-click-modal="false"
    v-bind="shellProps"
  >
    <BindingEditorMobile
      v-if="isMobile"
      :groups="bindableGroups"
      :selected-group="bindTabActive"
      :selected-ids="bindLeftSelected"
      :current-group-tunnels="currentGroupTunnels"
      :cart="bindCart"
      :can-select="canSelectTunnel"
      :previous-policy-name="getPreviousPolicyName"
      :cart-operation="getCartOperation"
      @update:selected-group="bindTabActive = $event"
      @toggle="toggleMobileTunnelSelection"
      @migrate="handleMigrateTunnel"
      @add="handleMobileAddToCart"
      @clear="clearLeftSelection"
      @remove="handleRemoveFromCart"
    />

    <BindingEditorDesktop
      v-else
      :groups="bindableGroups"
      :selected-group="bindTabActive"
      :tunnels="currentGroupTunnels"
      :cart="bindCart"
      :left-selected="bindLeftSelected"
      :right-selected="bindRightSelected"
      :can-select="canSelectTunnel"
      :previous-policy-name="getPreviousPolicyName"
      :cart-operation="getCartOperation"
      @update:selected-group="bindTabActive = $event"
      @update:left-selected="bindLeftSelected = $event"
      @update:right-selected="bindRightSelected = $event"
      @migrate="handleMigrateTunnel"
      @add="handleDesktopAdd"
      @remove="handleRemoveFromCart"
      @remove-selected="handleRemoveSelectedFromCart"
    />

    <div :class="['bind-footer', { 'bind-footer-mobile': isMobile }]">
      <span class="selected-count">最终目标 {{ bindCart.length }} 条</span>
      <el-space wrap size="small" class="footer-actions">
        <el-button @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="handleSubmit">确认提交</el-button>
      </el-space>
    </div>
  </component>
</template>

<style scoped>
.bind-dialog :deep(.el-dialog__body) {
  padding: var(--spacing-md);
}

.bind-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: var(--spacing-sm);
  padding-top: var(--spacing-md);
}

.selected-count {
  color: var(--el-text-color-secondary);
}

.bind-footer-mobile {
  flex: 0 0 auto;
  align-items: stretch;
  padding: var(--spacing-md) 0 max(var(--spacing-xs), env(safe-area-inset-bottom));
  border-top: 1px solid var(--el-border-color-lighter);
  background: var(--el-bg-color-overlay);
}

.bind-footer-mobile .selected-count {
  display: none;
}

.bind-footer-mobile .footer-actions {
  width: 100%;
}

.bind-footer-mobile .footer-actions :deep(.el-space__item) {
  flex: 1;
}

.bind-footer-mobile .footer-actions :deep(.el-button) {
  width: 100%;
  min-height: 44px;
  margin-left: 0;
}
</style>
