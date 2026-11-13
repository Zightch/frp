<script setup lang="ts">
import { useMobile } from '@/composables/useMobile'
import { useDiagnosticsView } from './diagnostics/useDiagnosticsView'
import SystemStatusTab from './diagnostics/SystemStatusTab.vue'
import GroupLoginTab from './diagnostics/GroupLoginTab.vue'
import ConnectionsTab from './diagnostics/ConnectionsTab.vue'
import CapturesTab from './diagnostics/CapturesTab.vue'

defineOptions({
  name: 'DiagnosticsView'
})

const { isMobile } = useMobile()

const {
  checking,
  authenticated,
  error,
  activeTab,
  system,
  systemLoading,
  groups,
  groupsLoading,
  onlineGroups,
  selectedGroupId,
  groupConnections,
  connectionsLoading,
  captures,
  capturesLoading,
  nowMs,
  refreshing,
  refreshActive,
  handleCloseConnection,
  handleStartCapture,
  handleStopCapture,
  handleDeleteCapture,
  handleDownloadCapture
} = useDiagnosticsView()
</script>

<template>
  <el-container
    v-loading="checking"
    element-loading-text="检查认证状态..."
    direction="vertical"
    class="diagnostics-view"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="refreshActive">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated">
      <div class="page-header">
        <el-row justify="space-between" align="middle">
          <h1>运行诊断</h1>
          <el-button :loading="refreshing" @click="refreshActive">刷新</el-button>
        </el-row>
      </div>

      <el-main class="diagnostics-main">
        <el-tabs v-model="activeTab" class="diagnostics-tabs">
          <el-tab-pane label="系统状态" name="system">
            <SystemStatusTab :system="system" :loading="systemLoading" :is-mobile="isMobile" />
          </el-tab-pane>

          <el-tab-pane label="分组登录" name="groups">
            <GroupLoginTab
              :groups="groups"
              :loading="groupsLoading"
              :now-ms="nowMs"
              :is-mobile="isMobile"
            />
          </el-tab-pane>

          <el-tab-pane label="连接管理" name="connections">
            <ConnectionsTab
              v-model:selected-group-id="selectedGroupId"
              :online-groups="onlineGroups"
              :connections="groupConnections"
              :connections-loading="connectionsLoading"
              :now-ms="nowMs"
              :is-mobile="isMobile"
              @close-connection="handleCloseConnection"
              @start-capture="handleStartCapture"
            />
          </el-tab-pane>

          <el-tab-pane label="抓包" name="captures">
            <CapturesTab
              :captures="captures"
              :captures-loading="capturesLoading"
              :groups="groups"
              :is-mobile="isMobile"
              @stop-capture="handleStopCapture"
              @delete-capture="handleDeleteCapture"
              @download-capture="handleDownloadCapture"
            />
          </el-tab-pane>
        </el-tabs>
      </el-main>
    </template>
  </el-container>
</template>

<style scoped>
.diagnostics-view {
  height: 100%;
}
.diagnostics-main {
  flex: 1;
  min-height: 0;
  padding: 0;
  overflow: auto;
}
.page-header {
  padding: 0;
}
.diagnostics-tabs :deep(.el-tabs__content) {
  padding-top: var(--spacing-base);
}
</style>
