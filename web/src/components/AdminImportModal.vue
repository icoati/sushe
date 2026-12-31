<template>
  <Modal :model-value="modelValue" :title="title" @update:model-value="(v) => { if (!v) onClose() }">
    <div class="space-y-4">
      <p class="text-sm text-muted-foreground leading-5">{{ description }}</p>

      <div class="rounded-xl border border-border bg-muted/40 px-3 py-2.5 text-xs text-muted-foreground space-y-1">
        <p><span class="font-medium text-foreground">模板列：</span>{{ columnsHint }}</p>
        <p>支持 .xlsx 或 .csv 文件；一次最多导入 500 行，空白行自动跳过。</p>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="btn-ghost !px-3 !py-2 text-sm" :disabled="downloading" @click="download">
          {{ downloading ? '下载中…' : '下载导入模板' }}
        </button>
        <span v-if="downloadError" class="text-xs text-destructive">{{ downloadError }}</span>
      </div>

      <div>
        <label class="block text-xs font-medium text-muted-foreground mb-1.5">选择要导入的文件</label>
        <input
          type="file"
          accept=".xlsx,.csv"
          class="block w-full text-sm text-foreground file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-brand-500/10 file:px-3 file:py-2 file:text-sm file:font-medium file:text-brand-600 hover:file:bg-brand-500/15 dark:file:text-brand-300"
          :disabled="loading"
          @change="onPick"
        />
        <p v-if="file" class="mt-1.5 text-[11px] text-muted-foreground">已选择：{{ file.name }}</p>
      </div>

      <p v-if="errorMsg" class="rounded-lg bg-destructive/10 px-3 py-2 text-sm text-destructive">{{ errorMsg }}</p>

      <div v-if="summary" class="rounded-xl border border-border p-3 space-y-2">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <span class="font-semibold text-foreground">导入结果</span>
          <span v-if="summary.created" class="text-emerald-600 dark:text-emerald-400">新增 {{ summary.created }}</span>
          <span v-if="summary.updated" class="text-sky-600 dark:text-sky-400">更新 {{ summary.updated }}</span>
          <span v-if="summary.skipped" class="text-muted-foreground">未变 {{ summary.skipped }}</span>
          <span v-if="summary.failed" class="text-destructive">失败 {{ summary.failed }}</span>
          <span v-if="!summary.created && !summary.updated && !summary.skipped && !summary.failed" class="text-muted-foreground">没有可导入的数据行</span>
        </div>
        <div v-if="summary.errors.length" class="max-h-48 overflow-auto rounded-lg border border-border divide-y divide-border text-xs">
          <div v-for="(e, i) in summary.errors" :key="i" class="flex items-start gap-2 px-2.5 py-1.5">
            <span class="shrink-0 text-muted-foreground tabular-nums">第 {{ e.row }} 行</span>
            <span v-if="e.name" class="shrink-0 max-w-[40%] truncate font-medium text-foreground" :title="e.name">{{ e.name }}</span>
            <span class="text-destructive break-words">{{ e.reason }}</span>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <button type="button" class="btn-ghost !px-4 !py-2 text-sm" :disabled="loading" @click="onClose">
        {{ summary ? '关闭' : '取消' }}
      </button>
      <button type="button" class="btn-brand !px-4 !py-2 text-sm" :disabled="!file || loading" @click="submit">
        {{ loading ? '导入中…' : '开始导入' }}
      </button>
    </template>
  </Modal>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import Modal from './Modal.vue'
import { toast } from '../utils/toast'

interface ImportSummary {
  created: number
  updated?: number
  skipped?: number
  failed: number
  errors: { row: number; name: string; reason: string }[]
}

interface ImportResponse {
  data?: {
    code?: number
    message?: string
    data?: ImportSummary
  }
}

const props = defineProps<{
  modelValue: boolean
  title: string
  description: string
  columnsHint: string
  templateFn: () => void | Promise<void>
  importFn: (file: File) => Promise<ImportResponse>
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  imported: []
}>()

const file = ref<File | null>(null)
const loading = ref(false)
const downloading = ref(false)
const errorMsg = ref('')
const downloadError = ref('')
const summary = ref<ImportSummary | null>(null)

watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      file.value = null
      loading.value = false
      downloading.value = false
      errorMsg.value = ''
      downloadError.value = ''
      summary.value = null
    }
  },
)

function onPick(event: Event) {
  const input = event.target as HTMLInputElement
  file.value = input.files?.[0] || null
  errorMsg.value = ''
  summary.value = null
}

function onClose() {
  if (loading.value) return
  emit('update:modelValue', false)
}

async function download() {
  downloading.value = true
  downloadError.value = ''
  try {
    await props.templateFn()
  } catch (err: any) {
    downloadError.value = err?.response?.data?.message || err?.message || '下载模板失败'
  } finally {
    downloading.value = false
  }
}

async function submit() {
  if (!file.value || loading.value) return
  loading.value = true
  errorMsg.value = ''
  summary.value = null
  try {
    const res = await props.importFn(file.value)
    if (res.data?.code !== 0) {
      errorMsg.value = res.data?.message || '导入失败'
      return
    }
    const data = res.data.data
    summary.value = {
      created: data?.created || 0,
      updated: data?.updated || 0,
      skipped: data?.skipped || 0,
      failed: data?.failed || 0,
      errors: Array.isArray(data?.errors) ? data!.errors : [],
    }
    if (summary.value.created || summary.value.updated) {
      toast(`导入完成：新增 ${summary.value.created}，更新 ${summary.value.updated || 0}，失败 ${summary.value.failed}`)
      emit('imported')
    } else if (summary.value.failed) {
      toast(`导入失败 ${summary.value.failed} 行，请查看失败原因`, 'error')
    }
  } catch (err: any) {
    errorMsg.value = err?.response?.data?.message || '导入失败，请重试'
  } finally {
    loading.value = false
  }
}
</script>
