<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { maxSessionCount, udpSessionsApi, type UdpSessionSettings } from '@/api'
import { useAuthGuard } from '@/composables/useAuthGuard'

const { ensureAuthenticated, error } = useAuthGuard()
const settings = ref<UdpSessionSettings>()
const limit = ref<number>()
const busy = ref(false)
const valid = computed(() => limit.value != null && Number.isInteger(limit.value)
  && limit.value >= 1 && limit.value <= maxSessionCount)

async function load() {
  if (!await ensureAuthenticated()) return
  busy.value = true
  const result = await udpSessionsApi.get()
  busy.value = false
  if (!result.data) {
    error.value = result.error || '无法加载 UDP 会话设置'
    return
  }
  error.value = ''
  settings.value = result.data
  limit.value = result.data.max_udp_sessions
}

async function save() {
  if (!valid.value || limit.value == null || busy.value) return
  busy.value = true
  const result = await udpSessionsApi.update(limit.value)
  busy.value = false
  if (!result.data) {
    ElMessage.error(result.error || '保存失败')
    return
  }
  settings.value = result.data
  limit.value = result.data.max_udp_sessions
  ElMessage.success('UDP 会话上限已保存')
}

onMounted(load)
</script>

<template>
  <el-alert v-if="error" :title="error" type="error" :closable="false">
    <el-button link @click="load">重试</el-button>
  </el-alert>
  <el-card v-else v-loading="busy" shadow="never">
    <el-form v-if="settings" label-position="top" :disabled="busy" @submit.prevent="save">
      <el-form-item label="全局 UDP 会话上限" :error="valid ? '' : '请输入正整数'">
        <el-input-number v-model="limit" :min="1" :max="maxSessionCount" :precision="0" />
      </el-form-item>
      <p>所有分组和 UDP 隧道共用此上限。请根据可用内存和套接字资源设置。单个隧道的上限默认为 {{ settings.default_tunnel }}，可在编辑隧道时修改。</p>
      <p>达到上限时，优先淘汰最久未活动的会话。正在传输的会话会保留。如果没有可淘汰的会话，将丢弃新来源的数据报。</p>
      <p>调低上限后，系统会在新建会话或下一轮空闲清理时回收超额会话。</p>
      <el-button type="primary" native-type="submit" :disabled="!valid || limit === settings.max_udp_sessions">保存</el-button>
      <el-button @click="limit = settings.default_global">填入默认值</el-button>
    </el-form>
  </el-card>
</template>

<style scoped>
p {
  max-width: 48em;
  color: var(--el-text-color-secondary);
  line-height: 1.6;
  font-size: 14px;
}
</style>
