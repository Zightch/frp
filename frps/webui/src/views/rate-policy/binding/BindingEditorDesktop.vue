<script setup lang="ts">
import { ArrowRight } from '@element-plus/icons-vue'
import type { TableInstance } from 'element-plus'
import { ref } from 'vue'
import type { TunnelBinding } from '@/api'

defineOptions({ name: 'BindingEditorDesktop' })

type BindableGroup = { id: number; name: string; tunnels: TunnelBinding[] }

defineProps<{
  groups: BindableGroup[]
  selectedGroup: string
  tunnels: TunnelBinding[]
  cart: TunnelBinding[]
  leftSelected: number[]
  rightSelected: number[]
  canSelect: (tunnel: TunnelBinding) => boolean
  previousPolicyName: (tunnelId: number) => string
  cartOperation: (tunnel: TunnelBinding) => string
}>()

const emit = defineEmits<{
  (event: 'update:selected-group', value: string): void
  (event: 'update:left-selected', value: number[]): void
  (event: 'update:right-selected', value: number[]): void
  (event: 'migrate', tunnel: TunnelBinding): void
  (event: 'add'): void
  (event: 'remove', tunnelId: number): void
  (event: 'remove-selected'): void
}>()

const leftTable = ref<TableInstance>()
const rightTable = ref<TableInstance>()

function clearLeft() {
  leftTable.value?.clearSelection()
  emit('update:left-selected', [])
}

function clearRight() {
  rightTable.value?.clearSelection()
  emit('update:right-selected', [])
}

function handleAdd() {
  emit('add')
  clearLeft()
}
</script>

<template>
  <div class="desktop-editor">
    <div class="source-pane">
      <el-tabs :model-value="selectedGroup" tab-position="left" class="group-tabs" @update:model-value="emit('update:selected-group', $event)">
        <el-tab-pane v-for="group in groups" :key="group.id" :label="group.name" :name="group.name">
          <template #label><span class="group-label">{{ group.name }}</span></template>
        </el-tab-pane>
      </el-tabs>
      <div class="table-pane">
        <el-table ref="leftTable" :data="tunnels" height="100%" @selection-change="emit('update:left-selected', $event.map((row: TunnelBinding) => row.id))">
          <el-table-column type="selection" width="40" :selectable="canSelect" />
          <el-table-column prop="name" label="隧道名称" min-width="120" />
          <el-table-column prop="protocol" label="类型" width="80" align="center">
            <template #default="{ row }"><el-tag size="small">{{ row.protocol.toUpperCase() }}</el-tag></template>
          </el-table-column>
          <el-table-column label="迁移前策略" min-width="110">
            <template #default="{ row }">{{ previousPolicyName(row.id) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="70" align="center">
            <template #default="{ row }"><el-button v-if="previousPolicyName(row.id)" link type="primary" size="small" @click="emit('migrate', row)">迁移</el-button></template>
          </el-table-column>
        </el-table>
        <el-space wrap size="small" class="actions">
          <el-button size="small" @click="leftTable?.toggleAllSelection()">全选</el-button>
          <el-button size="small" @click="clearLeft">清空</el-button>
        </el-space>
      </div>
    </div>

    <div class="transfer">
      <el-button type="primary" :icon="ArrowRight" :disabled="leftSelected.length === 0" @click="handleAdd">添加</el-button>
    </div>

    <div class="table-pane">
      <span class="target-title">当前策略目标集合 ({{ cart.length }})</span>
      <el-table ref="rightTable" :data="cart" height="100%" @selection-change="emit('update:right-selected', $event.map((row: TunnelBinding) => row.id))">
        <el-table-column type="selection" width="40" />
        <el-table-column prop="name" label="隧道名称" min-width="140" />
        <el-table-column prop="protocol" label="类型" width="80" align="center">
          <template #default="{ row }"><el-tag size="small">{{ row.protocol.toUpperCase() }}</el-tag></template>
        </el-table-column>
        <el-table-column label="当前操作" min-width="110"><template #default="{ row }">{{ cartOperation(row) }}</template></el-table-column>
        <el-table-column label="操作" width="70" align="center">
          <template #default="{ row }"><el-button link type="danger" size="small" @click="emit('remove', row.id)">移除</el-button></template>
        </el-table-column>
      </el-table>
      <el-space wrap size="small" class="actions">
        <el-button size="small" @click="rightTable?.toggleAllSelection()">全选</el-button>
        <el-button size="small" @click="clearRight">清空</el-button>
        <el-button size="small" type="danger" :disabled="rightSelected.length === 0" @click="emit('remove-selected')">移除</el-button>
      </el-space>
    </div>
  </div>
</template>

<style scoped>
.desktop-editor { display: flex; gap: var(--spacing-md); height: 560px; }
.source-pane { display: flex; flex: 0 0 560px; gap: var(--spacing-sm); min-width: 0; }
.group-tabs { flex: 0 0 112px; }
.group-tabs :deep(.el-tabs__header) { margin-right: 0; }
.group-tabs :deep(.el-tabs__content) { display: none; }
.group-tabs :deep(.el-tabs__nav-wrap),
.group-tabs :deep(.el-tabs__nav-scroll) { height: 100%; }
.group-tabs :deep(.el-tabs__nav-scroll) { overflow-y: auto; }
.group-tabs :deep(.el-tabs__nav) { height: auto; flex-direction: column; }
.group-tabs :deep(.el-tabs__item) { display: flex; align-items: center; justify-content: flex-end; height: auto; min-height: 40px; line-height: 18px; }
.group-label { display: block; max-width: 96px; overflow-wrap: anywhere; white-space: normal; text-align: right; }
.table-pane { display: flex; min-width: 0; flex: 1; flex-direction: column; }
.desktop-editor :deep(.cell) { overflow-wrap: anywhere; }
.transfer { display: flex; flex: 0 0 50px; align-items: center; justify-content: center; }
.target-title { padding-bottom: var(--spacing-sm); color: var(--el-text-color-primary); font-weight: 600; }
.actions { padding-top: var(--spacing-sm); }
</style>
