<script setup lang="ts">
import { computed } from 'vue'

interface Series {
  values: number[]
  color?: string
}

const props = defineProps<{
  series: Series[]
}>()

const width = 100
const height = 60

const lines = computed(() => {
  const max = Math.max(
    0,
    ...props.series.flatMap(item => item.values.filter(value => Number.isFinite(value)))
  )
  if (max <= 0) {
    return []
  }

  return props.series
    .filter(item => item.values.length >= 2)
    .map(item => ({
      color: item.color,
      points: item.values
        .map((value, index) => {
          const x = (index / (item.values.length - 1)) * width
          const bounded = Number.isFinite(value) && value > 0 ? value : 0
          const y = height - (bounded / max) * height
          return `${x.toFixed(2)},${y.toFixed(2)}`
        })
        .join(' ')
    }))
})
</script>

<template>
  <svg
    class="sparkline"
    :viewBox="`0 0 ${width} ${height}`"
    preserveAspectRatio="none"
    role="presentation"
  >
    <polyline
      v-for="(line, index) in lines"
      :key="index"
      :points="line.points"
      fill="none"
      :stroke="line.color || 'var(--el-color-primary)'"
      stroke-width="1.5"
      vector-effect="non-scaling-stroke"
      stroke-linejoin="round"
      stroke-linecap="round"
    />
  </svg>
</template>

<style scoped>
.sparkline {
  display: block;
  width: 100%;
  height: 60px;
}
</style>
