<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import type {
  RatePolicy,
  RatePolicyMode,
  RatePolicyPayload,
  RatePolicyUnit
} from '@/api'
import { useMobile } from '@/composables/useMobile'

defineOptions({
  name: 'RatePolicyFormDialog'
})

const props = defineProps<{
  modelValue: boolean
  mode: 'create' | 'edit'
  policy?: RatePolicy | null
  submitting: boolean
}>()

const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'submit', payload: RatePolicyPayload): void
}>()

const { isMobile } = useMobile()

const formRef = ref<FormInstance>()
const form = ref<{
  name: string
  mode: RatePolicyMode
  downlink_value: number | null
  downlink_unit: RatePolicyUnit
  uplink_value: number | null
  uplink_unit: RatePolicyUnit
}>({
  name: '',
  mode: 'independent',
  downlink_value: null,
  downlink_unit: 'M',
  uplink_value: null,
  uplink_unit: 'M'
})

const rules: FormRules<typeof form.value> = {
  name: [{ required: true, message: '请输入策略名称', trigger: 'blur' }],
  mode: [{ required: true, message: '请选择模式', trigger: 'change' }],
  downlink_value: [{ required: true, message: '请输入下行速率', trigger: 'blur' }],
  uplink_value: [{ required: true, message: '请输入上行速率', trigger: 'blur' }]
}

watch(
  () => [props.modelValue, props.mode, props.policy?.id] as const,
  async ([visible]) => {
    if (!visible) {
      return
    }

    if (props.mode === 'edit' && props.policy) {
      form.value = {
        name: props.policy.name,
        mode: props.policy.mode,
        downlink_value: props.policy.downlink_value,
        downlink_unit: props.policy.downlink_unit,
        uplink_value: props.policy.uplink_value,
        uplink_unit: props.policy.uplink_unit
      }
    } else {
      form.value = {
        name: '',
        mode: 'independent',
        downlink_value: null,
        downlink_unit: 'M',
        uplink_value: null,
        uplink_unit: 'M'
      }
    }

    await nextTick()
    formRef.value?.clearValidate()
  },
  { immediate: true }
)

async function handleSubmit() {
  const valid = await formRef.value?.validate().catch(() => false)
  if (!valid) {
    return
  }

  emit('submit', {
    name: form.value.name.trim(),
    mode: form.value.mode,
    downlink_value: form.value.downlink_value as number,
    downlink_unit: form.value.downlink_unit,
    uplink_value: form.value.uplink_value as number,
    uplink_unit: form.value.uplink_unit
  })
}
</script>

<template>
  <component
    :is="isMobile ? 'el-drawer' : 'el-dialog'"
    :model-value="modelValue"
    :title="mode === 'create' ? '新建策略' : '编辑策略'"
    v-bind="isMobile ? { direction: 'btt', size: '94%' } : { width: '400px' }"
    :class="{ 'mobile-modal-drawer': isMobile }"
    :close-on-click-modal="false"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      :label-width="isMobile ? 'auto' : '80px'"
      :label-position="isMobile ? 'top' : 'right'"
      :class="['policy-form', { 'mobile-form': isMobile }]"
    >
      <el-form-item label="名称" prop="name">
        <el-input v-model="form.name" placeholder="请输入策略名称" />
      </el-form-item>
      <el-form-item label="模式" prop="mode">
        <el-select
          v-model="form.mode"
          class="full-width"
          :disabled="mode === 'edit'"
        >
          <el-option label="独享" value="independent" />
          <el-option label="共享" value="shared" />
        </el-select>
      </el-form-item>

      <p class="rate-direction-hint">
        下行 = 公网客户端 → 本地服务；上行 = 本地服务 → 公网客户端。
      </p>

      <el-divider content-position="left">下行速率</el-divider>
      <el-form-item prop="downlink_value">
        <div class="rate-input-group">
          <el-input-number
            v-model="form.downlink_value"
            :min="1"
            :max="form.downlink_unit === 'K' ? 999999 : form.downlink_unit === 'M' ? 999 : 99"
            :controls="false"
            class="rate-value-input"
            placeholder="速率"
          />
          <el-select v-model="form.downlink_unit" class="rate-unit-select">
            <el-option label="kbps" value="K" />
            <el-option label="Mbps" value="M" />
            <el-option label="Gbps" value="G" />
          </el-select>
        </div>
      </el-form-item>

      <el-divider content-position="left">上行速率</el-divider>
      <el-form-item prop="uplink_value">
        <div class="rate-input-group">
          <el-input-number
            v-model="form.uplink_value"
            :min="1"
            :max="form.uplink_unit === 'K' ? 999999 : form.uplink_unit === 'M' ? 999 : 99"
            :controls="false"
            class="rate-value-input"
            placeholder="速率"
          />
          <el-select v-model="form.uplink_unit" class="rate-unit-select">
            <el-option label="kbps" value="K" />
            <el-option label="Mbps" value="M" />
            <el-option label="Gbps" value="G" />
          </el-select>
        </div>
      </el-form-item>
    </el-form>

    <template #footer>
      <div :class="{ 'policy-form-footer-mobile': isMobile }">
        <el-button @click="emit('update:modelValue', false)">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="handleSubmit">
          {{ mode === 'create' ? '创建' : '保存' }}
        </el-button>
      </div>
    </template>
  </component>
</template>

<style scoped>
.policy-form :deep(.el-form-item__label) {
  white-space: nowrap;
}

.full-width {
  width: 100%;
}

.rate-direction-hint {
  margin: 0 0 var(--el-component-size-small, 8px);
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.rate-input-group {
  display: grid;
  width: 100%;
  min-width: 0;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
  gap: var(--spacing-sm);
}

.rate-value-input,
.rate-unit-select {
  width: 100%;
  min-width: 0;
}

.policy-form-footer-mobile {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--spacing-sm);
}

.policy-form-footer-mobile .el-button {
  width: 100%;
  min-height: 44px;
  margin-left: 0;
}
</style>
