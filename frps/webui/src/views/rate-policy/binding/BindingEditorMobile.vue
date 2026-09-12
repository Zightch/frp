<script setup lang="ts">
import type { TunnelBinding } from '@/api'
import BindingSourceMobile from './BindingSourceMobile.vue'
import BindingTargetMobile from './BindingTargetMobile.vue'

defineOptions({ name: 'BindingEditorMobile' })

type BindableGroup = {
  id: number
  name: string
  tunnels: TunnelBinding[]
}

defineProps<{
  groups: BindableGroup[]
  selectedGroup: string
  selectedIds: number[]
  currentGroupTunnels: TunnelBinding[]
  cart: TunnelBinding[]
  canSelect: (tunnel: TunnelBinding) => boolean
  previousPolicyName: (tunnelId: number) => string
  cartOperation: (tunnel: TunnelBinding) => string
}>()

const emit = defineEmits<{
  (event: 'update:selected-group', value: string): void
  (event: 'toggle', tunnelId: number, selected: boolean): void
  (event: 'migrate', tunnel: TunnelBinding): void
  (event: 'add'): void
  (event: 'clear'): void
  (event: 'remove', tunnelId: number): void
}>()

function handleToggle(tunnelId: number, selected: boolean) {
  emit('toggle', tunnelId, selected)
}
</script>

<template>
  <div class="binding-editor-mobile">
    <BindingSourceMobile
      :groups="groups"
      :selected-group="selectedGroup"
      :selected-ids="selectedIds"
      :tunnels="currentGroupTunnels"
      :can-select="canSelect"
      :previous-policy-name="previousPolicyName"
      @update:selected-group="emit('update:selected-group', $event)"
      @toggle="handleToggle"
      @migrate="emit('migrate', $event)"
      @add="emit('add')"
      @clear="emit('clear')"
    />
    <BindingTargetMobile :tunnels="cart" :operation="cartOperation" @remove="emit('remove', $event)" />
  </div>
</template>

<style scoped>
.binding-editor-mobile {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  padding-bottom: var(--spacing-base);
}
</style>
