<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { RouterView, useRouter } from 'vue-router'
import { authApi, systemApi } from '@/api'
import { ElMessage } from 'element-plus'
import { useMobile } from '@/composables/useMobile'

const router = useRouter()
const { isMobile } = useMobile()
const drawerVisible = ref(false)
const processID = ref<number | null>(null)

onMounted(async () => {
  const result = await systemApi.info()
  if (result.data) {
    processID.value = result.data.pid
  }
})

async function handleLogout() {
  const result = await authApi.logout()
  if (result.error) {
    ElMessage.error(result.error)
    return
  }
  ElMessage.success('已退出登录')
  router.replace({ name: 'Login' })
}

function handleMenuSelect() {
  if (isMobile.value) {
    drawerVisible.value = false
  }
}
</script>

<template>
  <el-container :class="['main-layout', { 'main-layout-mobile': isMobile }]">
    <el-header class="main-header">
      <span class="header-title">
        frps
        <span v-if="processID !== null" class="header-pid">pid: {{ processID }}</span>
      </span>

      <!-- Mobile menu toggle -->
      <el-button v-if="isMobile" text class="menu-toggle" title="打开导航" aria-label="打开导航" @click="drawerVisible = true">
        <el-icon><Menu /></el-icon>
      </el-button>

      <!-- Desktop logout button -->
      <el-button v-if="!isMobile" text @click="handleLogout">退出登录</el-button>
    </el-header>

    <el-container class="main-body">
      <!-- Desktop Aside -->
      <el-aside v-if="!isMobile" width="var(--aside-width)" class="main-aside">
        <el-menu router :default-active="$route.path">
          <el-menu-item index="/proxy-groups">
            <el-icon><Connection /></el-icon>
            <span>分组配置</span>
          </el-menu-item>
          <el-menu-item index="/rate-policies">
            <el-icon><Timer /></el-icon>
            <span>限速策略</span>
          </el-menu-item>
          <el-menu-item index="/certificate-assets">
            <el-icon><Key /></el-icon>
            <span>证书资产</span>
          </el-menu-item>
          <el-menu-item index="/diagnostics">
            <el-icon><Monitor /></el-icon>
            <span>运行诊断</span>
          </el-menu-item>
          <el-menu-item index="/settings/entry-certificates">
            <el-icon><Setting /></el-icon>
            <span>系统设置</span>
          </el-menu-item>
        </el-menu>
      </el-aside>

      <!-- Mobile Drawer -->
      <el-drawer
        v-model="drawerVisible"
        direction="ltr"
        :show-close="false"
        size="200px"
        class="mobile-drawer"
      >
        <template #header>
          <span class="drawer-title">frps</span>
        </template>
        <el-menu router :default-active="$route.path" @select="handleMenuSelect">
          <el-menu-item index="/proxy-groups">
            <el-icon><Connection /></el-icon>
            <span>分组配置</span>
          </el-menu-item>
          <el-menu-item index="/rate-policies">
            <el-icon><Timer /></el-icon>
            <span>限速策略</span>
          </el-menu-item>
          <el-menu-item index="/certificate-assets">
            <el-icon><Key /></el-icon>
            <span>证书资产</span>
          </el-menu-item>
          <el-menu-item index="/diagnostics">
            <el-icon><Monitor /></el-icon>
            <span>运行诊断</span>
          </el-menu-item>
          <el-menu-item index="/settings/entry-certificates">
            <el-icon><Setting /></el-icon>
            <span>系统设置</span>
          </el-menu-item>
        </el-menu>
        <template #footer>
          <el-button text class="drawer-logout" @click="handleLogout">
            <el-icon><SwitchButton /></el-icon>
            <span>退出登录</span>
          </el-button>
        </template>
      </el-drawer>

      <el-main :class="['main-content', { 'main-content-mobile': isMobile }]">
        <RouterView />
      </el-main>
    </el-container>
  </el-container>
</template>

<style scoped>
.main-layout {
  min-height: 100vh;
  height: 100dvh;
  min-width: var(--min-content-width);
  overflow: hidden;
}

.main-layout-mobile {
  min-width: auto;
  height: 100dvh;
}

.main-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-shrink: 0;
  padding-left: max(var(--spacing-lg), env(safe-area-inset-left));
  padding-right: max(var(--spacing-lg), env(safe-area-inset-right));
}

.header-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.header-pid {
  margin-left: var(--spacing-sm);
  font-size: 12px;
  font-weight: 400;
  color: var(--el-text-color-secondary);
}

.menu-toggle {
  padding: var(--spacing-sm);
}

.main-body {
  flex: 1;
  min-height: 0;
  overflow: hidden;
}

.main-aside {
  overflow: hidden;
}

.main-content {
  overflow: auto;
  min-width: 0;
}

.main-content-mobile {
  padding: var(--spacing-md) max(var(--spacing-md), env(safe-area-inset-right))
    var(--spacing-xl) max(var(--spacing-md), env(safe-area-inset-left));
  overflow-x: hidden;
  overflow-y: auto;
}

/* Mobile Drawer Styles */
.drawer-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--el-text-color-primary);
}

.drawer-logout {
  width: 100%;
  justify-content: flex-start;
  gap: var(--spacing-xs);
  color: var(--el-text-color-regular);
}

.main-layout-mobile .main-header {
  padding-top: env(safe-area-inset-top);
}

.main-layout-mobile .header-title {
  font-size: 17px;
}

.main-layout-mobile .menu-toggle {
  min-width: 44px;
  min-height: 44px;
}

.main-layout-mobile .main-content-mobile :deep(.el-button),
.main-layout-mobile .main-content-mobile :deep(.el-button--small) {
  min-height: 40px;
}

.main-layout-mobile .main-content-mobile :deep(.el-button.is-circle) {
  min-width: 40px;
}
</style>
