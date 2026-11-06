import type { FormRules } from 'element-plus'
import type { CertificateAssetGenerateKeyAlgorithm } from '@/api'

export type GenerateKeyFormModel = {
  key_algorithm: CertificateAssetGenerateKeyAlgorithm
  key_bits: number
}

export type GenerateKeyBitsOption = {
  value: number
  label: string
}

export const generateKeyAlgorithmOptions: Array<{ value: CertificateAssetGenerateKeyAlgorithm; label: string }> = [
  { value: 'ecdsa', label: 'ECDSA' },
  { value: 'rsa', label: 'RSA' },
  { value: 'ed25519', label: 'Ed25519' }
]

export const generateKeyBitsOptionsByAlgorithm: Record<CertificateAssetGenerateKeyAlgorithm, GenerateKeyBitsOption[]> = {
  ecdsa: [
    { value: 256, label: '256 (P-256)' },
    { value: 384, label: '384 (P-384)' },
    { value: 521, label: '521 (P-521)' }
  ],
  rsa: [
    { value: 2048, label: '2048' },
    { value: 3072, label: '3072' },
    { value: 4096, label: '4096' },
    { value: 6144, label: '6144' },
    { value: 8192, label: '8192' }
  ],
  ed25519: [
    { value: 256, label: '256 (fixed)' }
  ]
}

export const minimumRSAGenerateKeyBits = 2048

export function createValidityDaysValidator(maxDays: number) {
  return (_rule: unknown, value: number) => {
    if (!Number.isInteger(value) || value < 1 || value > maxDays) {
      return Promise.reject(new Error(`有效期必须为 1-${maxDays} 天的整数`))
    }
    return Promise.resolve()
  }
}

export function getGenerateKeyBitsOptions(algorithm: CertificateAssetGenerateKeyAlgorithm): GenerateKeyBitsOption[] {
  return generateKeyBitsOptionsByAlgorithm[algorithm] || generateKeyBitsOptionsByAlgorithm.ecdsa
}

export function isCustomGenerateKeyBitsAlgorithm(algorithm: CertificateAssetGenerateKeyAlgorithm): boolean {
  return algorithm === 'rsa'
}

export function syncGenerateKeyBits(form: GenerateKeyFormModel) {
  if (isCustomGenerateKeyBitsAlgorithm(form.key_algorithm)) {
    if (!Number.isInteger(form.key_bits) || form.key_bits < minimumRSAGenerateKeyBits) {
      form.key_bits = minimumRSAGenerateKeyBits
    }
    return
  }

  const options = getGenerateKeyBitsOptions(form.key_algorithm)
  if (!options.some(option => option.value === form.key_bits)) {
    form.key_bits = options[0].value
  }
}

export function createGenerateKeyBitsValidator(getForm: () => GenerateKeyFormModel) {
  return (_rule: unknown, value: number) => {
    if (getForm().key_algorithm === 'rsa') {
      if (!Number.isInteger(value) || value < minimumRSAGenerateKeyBits || value % 8 !== 0) {
        return Promise.reject(new Error(`RSA 密钥长度必须是大于等于 ${minimumRSAGenerateKeyBits} 的 8 的倍数`))
      }
      return Promise.resolve()
    }

    const allowed = getGenerateKeyBitsOptions(getForm().key_algorithm).map(option => option.value)
    if (!allowed.includes(value)) {
      return Promise.reject(new Error('请选择匹配当前算法的密钥长度'))
    }
    return Promise.resolve()
  }
}

export function createGenerateCaFormRules(getForm: () => GenerateKeyFormModel): FormRules {
  return {
    name: [{ required: true, message: '请输入名称', trigger: 'blur' }],
    common_name: [{ required: true, message: '请输入 Common Name', trigger: 'blur' }],
    validity_days: [{ asyncValidator: createValidityDaysValidator(3650), trigger: ['blur', 'change'] }],
    key_algorithm: [{ required: true, message: '请选择密钥算法', trigger: 'change' }],
    key_bits: [{ asyncValidator: createGenerateKeyBitsValidator(getForm), trigger: ['blur', 'change'] }]
  }
}

export function createGenerateCertFormRules(getForm: () => GenerateKeyFormModel): FormRules {
  return {
    name: [{ required: true, message: '请输入名称', trigger: 'blur' }],
    issuer_asset_id: [{ required: true, message: '请选择签发 CA', trigger: 'change' }],
    common_name: [{ required: true, message: '请输入 Common Name', trigger: 'blur' }],
    validity_days: [{ asyncValidator: createValidityDaysValidator(3650), trigger: ['blur', 'change'] }],
    key_algorithm: [{ required: true, message: '请选择密钥算法', trigger: 'change' }],
    key_bits: [{ asyncValidator: createGenerateKeyBitsValidator(getForm), trigger: ['blur', 'change'] }]
  }
}
