<script setup lang="ts">
import { RouterView } from 'vue-router'
</script>

<template>
  <el-container class="blank-layout">
    <el-main class="blank-main">
      <div class="center-wrapper">
        <RouterView />
      </div>
    </el-main>
  </el-container>
</template>

<style scoped>
.blank-layout {
  min-height: 100dvh;
  background-color: var(--el-bg-color-page);
}

.blank-main {
  display: flex;
  justify-content: center;
  align-items: center;
  padding: max(var(--spacing-base), env(safe-area-inset-top)) max(var(--spacing-base), env(safe-area-inset-right)) max(var(--spacing-base), env(safe-area-inset-bottom)) max(var(--spacing-base), env(safe-area-inset-left));
}

.center-wrapper {
  width: 100%;
  max-width: var(--login-card-max-width);
}

.center-wrapper :deep(.el-input__wrapper),
.center-wrapper :deep(.el-button) {
  min-height: 44px;
}
</style>
