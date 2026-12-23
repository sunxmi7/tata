<script lang="ts" setup>
import type { AndroidDownload } from '#/api/tata';

import { computed, onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Form, Input, Progress, Switch, Upload, message } from 'ant-design-vue';
import dayjs, { type Dayjs } from 'dayjs';

import { getAndroidDownload, updateAndroidDownload, uploadAndroidAPK } from '#/api/tata';

import { hasTataWrite } from '../access';

const canWrite = computed(() => hasTataWrite('content'));
const loading = ref(false);
const saving = ref(false);
const uploading = ref(false);
const uploadPercent = ref(0);
const row = ref<AndroidDownload | null>(null);
const enabled = ref(false);
const startAt = ref('');
const endAt = ref('');

function textOf(value: unknown) {
  return typeof value === 'string' ? value : '';
}

function apply(data: AndroidDownload) {
  row.value = data;
  enabled.value = data.enabled;
  startAt.value = textOf(data.start_at);
  endAt.value = textOf(data.end_at);
}

function toPicker(value: string) {
  if (!value.trim()) {
    return undefined;
  }
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed : undefined;
}

function popupContainer() {
  return document.body;
}

async function load() {
  loading.value = true;
  try {
    apply(await getAndroidDownload());
  } finally {
    loading.value = false;
  }
}

async function save() {
  saving.value = true;
  try {
    apply(
      await updateAndroidDownload({
        enabled: enabled.value,
        start_at: startAt.value,
        end_at: endAt.value,
      }),
    );
    message.success('已保存');
  } finally {
    saving.value = false;
  }
}

async function onUpload(file: File) {
  const name = file.name.toLowerCase();
  if (!name.endsWith('.apk')) {
    message.error('请上传 apk 安装包');
    return false;
  }
  if (file.size > 300 * 1024 * 1024) {
    message.error('安装包过大');
    return false;
  }
  uploading.value = true;
  uploadPercent.value = 0;
  try {
    apply(await uploadAndroidAPK(file, (percent) => {
      uploadPercent.value = percent;
    }));
    uploadPercent.value = 100;
    message.success('安装包已更新');
  } catch {
    uploadPercent.value = 0;
  } finally {
    uploading.value = false;
  }
  return false;
}

async function copyLink() {
  const url = row.value?.url || '';
  if (!url) {
    return;
  }
  await navigator.clipboard.writeText(url);
  message.success('已复制');
}

onMounted(load);
</script>

<template>
  <Page title="安卓下载">
    <Form layout="vertical" style="max-width: 560px">
      <Form.Item label="当前状态">
        <Input :value="row?.status || (loading ? '加载中' : '')" disabled />
      </Form.Item>
      <Form.Item label="下载链接">
        <Input :value="row?.url || ''" disabled />
        <Button class="mt-2" @click="copyLink">复制链接</Button>
      </Form.Item>
      <Form.Item label="安装包">
        <div class="mb-2">{{ row?.filename || '未上传' }}</div>
        <Upload
          v-if="canWrite"
          accept=".apk"
          :max-count="1"
          :show-upload-list="false"
          :before-upload="onUpload"
        >
          <Button :disabled="uploading" :loading="uploading">上传 APK</Button>
        </Upload>
        <div v-if="uploading" class="mt-2">
          <Progress :percent="uploadPercent" status="active" />
          <div>{{ uploadPercent >= 99 ? '安装包已传到服务器，正在保存' : '正在上传' }}</div>
        </div>
      </Form.Item>
      <Form.Item label="开关">
        <Switch v-model:checked="enabled" :disabled="!canWrite || !row?.has_file" />
      </Form.Item>
      <Form.Item label="开始时间">
        <DatePicker
          show-time
          format="YYYY-MM-DD HH:mm"
          placeholder="不限制"
          :disabled="!canWrite"
          :get-popup-container="popupContainer"
          :value="toPicker(startAt)"
          @change="(value) => (startAt = value ? (value as Dayjs).format() : '')"
        />
      </Form.Item>
      <Form.Item label="结束时间">
        <DatePicker
          show-time
          format="YYYY-MM-DD HH:mm"
          placeholder="不限制"
          :disabled="!canWrite"
          :get-popup-container="popupContainer"
          :value="toPicker(endAt)"
          @change="(value) => (endAt = value ? (value as Dayjs).format() : '')"
        />
      </Form.Item>
      <Button v-if="canWrite" type="primary" :loading="saving" @click="save">保存</Button>
    </Form>
  </Page>
</template>
