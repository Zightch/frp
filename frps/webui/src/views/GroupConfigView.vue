<script setup lang="ts">
import { maxSessionCount } from '@/api'
import GroupConfigMobile from './group-config/GroupConfigMobile.vue'
import { useGroupConfigView } from './group-config/useGroupConfigView'

defineOptions({
  name: 'GroupConfigView'
})

const {
  checking,
  authenticated,
  groups,
  selectedGroupId,
  selectedGroup,
  filteredTunnels,
  loading,
  error,
  isMobile,
  localIPsLoading,
  groupDialogVisible,
  groupDialogMode,
  groupFormRef,
  groupSubmitting,
  groupForm,
  groupFormRules,
  editingGroupStatus,
  editingGroupStatusReason,
  newKeyVisible,
  newKeyValue,
  tunnelDrawerVisible,
  tunnelDrawerMode,
  tunnelFormRef,
  tunnelSubmitting,
  tunnelForm,
  tunnelFormRules,
  loadData,
  effectiveIPOptions,
  getGroupRowClass,
  handleGroupRowClick,
  formatRemotePort,
  formatLocalAddr,
  handleTunnelRemoteTypeChange,
  validateTunnelPortFields,
  openCreateGroupDialog,
  openEditGroupDialog,
  submitGroupForm,
  handleDeleteGroup,
  handleRotateKey,
  openCreateTunnelDrawer,
  openEditTunnelDrawer,
  submitTunnelForm,
  handleDeleteTunnel,
  copyKey,
  handleMobileRotateKey,
  handleMobileEditGroup,
  handleMobileDeleteGroup,
  handleMobileEditTunnel,
  handleMobileDeleteTunnel
} = useGroupConfigView()
</script>

<template>
  <el-container
    v-loading="checking"
    element-loading-text="检查认证状态..."
    direction="vertical"
    class="group-config-view"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="loadData">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated && !isMobile">
      <div class="page-header">
        <el-row justify="space-between" align="middle">
          <h1>分组配置</h1>
          <el-button @click="loadData" :loading="loading">刷新</el-button>
        </el-row>
      </div>

      <el-card
        v-if="selectedGroup"
        class="selected-group-card"
      >
        <el-row justify="space-between" align="middle" :gutter="12">
          <el-col :xs="24" :lg="16">
            <el-space
              wrap
              alignment="center"
              size="small"
              class="group-info-bar"
            >
              <span class="group-info-item">
                <span class="group-info-label">分组</span>
                <span class="group-info-value">{{ selectedGroup.name }}</span>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">状态</span>
                <span class="group-info-value">
                  <el-tooltip
                    v-if="selectedGroup.status === '异常' && selectedGroup.status_reason"
                    :content="selectedGroup.status_reason"
                    placement="top"
                  >
                    <el-tag type="danger" size="small">{{ selectedGroup.status }}</el-tag>
                  </el-tooltip>
                  <el-tag
                    v-else
                    :type="selectedGroup.status === '启用' ? 'success' : selectedGroup.status === '禁用' ? 'info' : 'danger'"
                    size="small"
                  >
                    {{ selectedGroup.status }}
                  </el-tag>
                </span>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">Client ID</span>
                <code class="group-info-code">{{ selectedGroup.client_id }}</code>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">生效 IP</span>
                <span class="group-info-value">{{ selectedGroup.effective_ip }}</span>
              </span>
            </el-space>
          </el-col>
          <el-col :xs="24" :lg="8">
            <el-space
              wrap
              alignment="center"
              class="group-actions"
            >
              <el-button size="small" @click="handleRotateKey(selectedGroup)">重置密钥</el-button>
              <el-button size="small" @click="openEditGroupDialog(selectedGroup)">编辑</el-button>
              <el-button size="small" type="danger" @click="handleDeleteGroup(selectedGroup)">删除</el-button>
            </el-space>
          </el-col>
        </el-row>
      </el-card>

      <el-main class="content-main">
        <el-row :gutter="16" class="content-row">
          <el-col :xs="24" :md="7" :lg="6" class="list-col">
            <el-card class="list-card">
              <template #header>
                <el-row justify="space-between" align="middle">
                  <span class="list-title">分组列表</span>
                  <el-button type="primary" size="small" @click="openCreateGroupDialog">新建分组</el-button>
                </el-row>
              </template>
              <el-empty v-if="groups.length === 0" description="暂无分组" />
              <el-table
                v-else
                :data="groups"
                height="100%"
                stripe
                @row-click="handleGroupRowClick"
                :row-class-name="getGroupRowClass"
                highlight-current-row
                v-loading="loading"
              >
                <el-table-column prop="name" label="名称" />
                <el-table-column label="状态" width="100" align="center">
                  <template #default="{ row }">
                    <el-tooltip
                      v-if="row.status === '异常' && row.status_reason"
                      :content="row.status_reason"
                      placement="top"
                    >
                      <el-tag type="danger" size="small">{{ row.status }}</el-tag>
                    </el-tooltip>
                    <el-tag
                      v-else
                      :type="row.status === '启用' ? 'success' : row.status === '禁用' ? 'info' : 'danger'"
                      size="small"
                    >
                      {{ row.status }}
                    </el-tag>
                  </template>
                </el-table-column>
              </el-table>
            </el-card>
          </el-col>

          <el-col
            :xs="24"
            :md="17"
            :lg="18"
            class="list-col tunnel-list-col"
          >
            <el-card class="list-card">
              <template #header>
                <el-row justify="space-between" align="middle">
                  <span class="list-title">隧道列表</span>
                  <el-button v-if="selectedGroupId" type="primary" size="small" @click="openCreateTunnelDrawer">新建隧道</el-button>
                </el-row>
              </template>
              <el-empty v-if="!selectedGroupId" description="暂无隧道" />
              <el-empty v-else-if="filteredTunnels.length === 0" description="该分组暂无隧道" />
              <el-table v-else :data="filteredTunnels" height="100%" stripe>
                <el-table-column prop="name" label="名称" width="120" fixed="left" />
                <el-table-column prop="protocol" label="协议" width="70" align="center">
                  <template #default="{ row }">
                    <el-tag size="small">{{ row.protocol.toUpperCase() }}</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="远端" width="120">
                  <template #default="{ row }">
                    {{ formatRemotePort(row) }}
                  </template>
                </el-table-column>
                <el-table-column label="本地">
                  <template #default="{ row }">
                    {{ formatLocalAddr(row) }}
                  </template>
                </el-table-column>
                <el-table-column label="状态" width="80" align="center">
                  <template #default="{ row }">
                    <el-tooltip
                      v-if="row.status === '异常' && row.status_reason"
                      :content="row.status_reason"
                      placement="top"
                    >
                      <el-tag type="danger" size="small">{{ row.status }}</el-tag>
                    </el-tooltip>
                    <el-tag
                      v-else
                      :type="row.status === '启用' ? 'success' : row.status === '禁用' ? 'info' : 'danger'"
                      size="small"
                    >
                      {{ row.status }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="操作" width="120" align="center" fixed="right">
                  <template #default="{ row }">
                    <el-button link type="primary" size="small" @click="openEditTunnelDrawer(row)">编辑</el-button>
                    <el-button link type="danger" size="small" @click="handleDeleteTunnel(row)">删除</el-button>
                  </template>
                </el-table-column>
              </el-table>
            </el-card>
          </el-col>
        </el-row>
      </el-main>
    </template>

    <GroupConfigMobile
      v-else-if="authenticated"
      :groups="groups"
      :selected-group-id="selectedGroupId"
      :selected-group="selectedGroup"
      :filtered-tunnels="filteredTunnels"
      :loading="loading"
      :format-remote-port="formatRemotePort"
      :format-local-addr="formatLocalAddr"
      @refresh="loadData"
      @select-group="selectedGroupId = $event"
      @create-group="openCreateGroupDialog"
      @rotate-key="handleMobileRotateKey"
      @edit-group="handleMobileEditGroup"
      @delete-group="handleMobileDeleteGroup"
      @create-tunnel="openCreateTunnelDrawer"
      @edit-tunnel="handleMobileEditTunnel"
      @delete-tunnel="handleMobileDeleteTunnel"
    />
    <!-- Group create/edit dialog -->
    <component
      :is="isMobile ? 'el-drawer' : 'el-dialog'"
      v-model="groupDialogVisible"
      :title="groupDialogMode === 'create' ? '新建分组' : '编辑分组'"
      v-bind="isMobile ? { direction: 'btt', size: '88%' } : { width: '400px' }"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <el-alert
        v-if="groupDialogMode === 'edit' && editingGroupStatus === '异常' && editingGroupStatusReason"
        type="error"
        :closable="false"
        show-icon
        class="dialog-alert"
      >
        <template #title>当前状态：异常</template>
        {{ editingGroupStatusReason }}
      </el-alert>
      <el-form
        ref="groupFormRef"
        :model="groupForm"
        :rules="groupFormRules"
        :label-width="isMobile ? 'auto' : '108px'"
        :label-position="isMobile ? 'top' : 'right'"
        :class="['group-form', { 'mobile-form': isMobile }]"
      >
        <el-form-item label="名称" prop="name">
          <el-input v-model="groupForm.name" placeholder="请输入分组名称" />
        </el-form-item>
        <el-form-item label="生效 IP" prop="effective_ip">
          <el-select
            v-model="groupForm.effective_ip"
            placeholder="请选择生效 IP"
            class="full-width"
            :loading="localIPsLoading"
          >
            <el-option
              v-for="opt in effectiveIPOptions()"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
              :disabled="opt.disabled"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="groupForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="groupDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="groupSubmitting" @click="submitGroupForm">
          {{ groupDialogMode === 'create' ? '创建' : '保存' }}
        </el-button>
      </template>
    </component>

    <!-- New login key display dialog -->
    <component
      :is="isMobile ? 'el-drawer' : 'el-dialog'"
      v-model="newKeyVisible"
      title="客户端登录 Key 已生成"
      v-bind="isMobile ? { direction: 'btt', size: '62%' } : { width: '500px' }"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <el-input :model-value="newKeyValue" readonly>
        <template #append>
          <el-button @click="copyKey(newKeyValue)">复制</el-button>
        </template>
      </el-input>
      <el-alert type="warning" :closable="false" show-icon class="key-warning">
        <template #title>此 Key 仅显示一次，关闭后将无法再次查看。</template>
      </el-alert>
      <template #footer>
        <el-button type="primary" @click="newKeyVisible = false">我已保存</el-button>
      </template>
    </component>

    <!-- Tunnel create/edit drawer -->
    <el-drawer
      v-model="tunnelDrawerVisible"
      :title="tunnelDrawerMode === 'create' ? '新建隧道' : '编辑隧道'"
      :direction="isMobile ? 'btt' : 'rtl'"
      :size="isMobile ? '94%' : '400px'"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <el-form
        ref="tunnelFormRef"
        :model="tunnelForm"
        :rules="tunnelFormRules"
        :label-width="isMobile ? 'auto' : '100px'"
        :label-position="isMobile ? 'top' : 'right'"
        :class="['tunnel-form', { 'mobile-form': isMobile }]"
      >
        <el-form-item label="名称" prop="name">
          <el-input v-model="tunnelForm.name" placeholder="请输入隧道名称" />
        </el-form-item>
        <el-form-item label="协议" prop="protocol">
          <el-select v-model="tunnelForm.protocol" class="full-width">
            <el-option label="TCP" value="tcp" />
            <el-option label="UDP" value="udp" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="tunnelForm.protocol === 'udp'" label="会话上限" prop="max_udp_sessions">
          <el-input-number
            v-model="tunnelForm.max_udp_sessions"
            :min="1"
            :max="maxSessionCount"
            :precision="0"
            :controls="false"
            class="full-width"
            placeholder="请输入正整数"
          />
          <el-text type="info" size="small">同一隧道的所有端口共用此上限，同时受全局上限约束。</el-text>
        </el-form-item>
        <el-form-item label="远端类型" prop="remote_type">
          <el-select
            v-model="tunnelForm.remote_type"
            class="full-width"
            @change="handleTunnelRemoteTypeChange"
          >
            <el-option label="单端口" value="single" />
            <el-option label="端口范围" value="range" />
          </el-select>
        </el-form-item>
        <el-form-item label="远端端口" prop="remote_start">
          <el-input-number
            v-model="tunnelForm.remote_start"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="端口号"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item v-if="tunnelForm.remote_type === 'range'" label="远端结束" prop="remote_end">
          <el-input-number
            v-model="tunnelForm.remote_end"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="结束端口"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item label="本地地址" prop="local_host">
          <el-input v-model="tunnelForm.local_host" placeholder="IP 或域名" />
        </el-form-item>
        <el-form-item label="本地端口" prop="local_start">
          <el-input-number
            v-model="tunnelForm.local_start"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="端口号"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item v-if="tunnelForm.remote_type === 'range'" label="本地结束" prop="local_end">
          <el-input-number
            v-model="tunnelForm.local_end"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="结束端口"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item label="启用" prop="enabled">
          <el-switch v-model="tunnelForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="tunnelDrawerVisible = false">取消</el-button>
        <el-button type="primary" :loading="tunnelSubmitting" @click="submitTunnelForm">
          {{ tunnelDrawerMode === 'create' ? '创建' : '保存' }}
        </el-button>
      </template>
    </el-drawer>
  </el-container>
</template>

<style scoped>
.group-config-view {
  height: 100%;
}
.page-header {
  padding: 0;
}
.selected-group-card {
  margin-top: var(--spacing-base);
}
.selected-group-card :deep(.el-card__body) {
  padding: var(--spacing-md) var(--spacing-lg);
}
.group-info-bar {
  width: 100%;
  row-gap: var(--spacing-sm);
}
.group-info-item {
  display: inline-flex;
  align-items: center;
  gap: var(--spacing-sm);
  min-height: 32px;
  padding-right: var(--spacing-lg);
}
.group-info-item + .group-info-item {
  border-left: 1px solid var(--el-border-color-light);
  padding-left: var(--spacing-lg);
}
.group-info-label {
  color: var(--el-text-color-secondary);
}
.group-info-value,
.group-info-code {
  display: inline-flex;
  align-items: center;
}
.group-info-code {
  line-height: 1;
}
.group-actions {
  width: 100%;
  justify-content: flex-end;
}
.content-main {
  padding: var(--spacing-base) 0 0 0;
  flex: 1;
  overflow: hidden;
}
.content-row {
  height: 100%;
}
.list-col {
  height: 100%;
  display: flex;
}
.tunnel-list-col {
  margin-top: 0;
}
.list-card {
  width: 100%;
  display: flex;
  flex-direction: column;
}
.list-title {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
:deep(.selectable-row) {
  cursor: pointer;
}
:deep(.selected-row) {
  background-color: var(--el-color-primary-light-9);
}
.dialog-alert {
  margin-bottom: var(--spacing-md);
}
.group-form :deep(.el-form-item__label) {
  white-space: nowrap;
}
.key-warning {
  margin-top: var(--spacing-md);
}
.tunnel-form {
  padding-bottom: var(--spacing-md);
}
</style>
