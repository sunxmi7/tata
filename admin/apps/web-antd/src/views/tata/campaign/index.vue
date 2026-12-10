<script lang="ts" setup>
import type { UploadFile } from 'ant-design-vue';

import { onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Input, Table, Upload, message } from 'ant-design-vue';
import dayjs, { type Dayjs } from 'dayjs';

import { fileListFromURL, fileListToURL, imageUploadProps } from '#/api/core/upload';
import { createCopy, getCopy, updateCopy } from '#/api/tata';

import { hasTataWrite } from '../access';

const canWrite = hasTataWrite('content');
const campaigns = ref<Record<string, unknown>[]>([]);
const imageFiles = ref<Record<string, UploadFile[]>>({});

function campaignID(row: Record<string, unknown>) {
  return String(row.campaign_id || '');
}

function syncImages(items: Record<string, unknown>[]) {
  const next: Record<string, UploadFile[]> = {};
  for (const row of items) {
    const id = campaignID(row);
    const url = typeof row.image_url === 'string' ? row.image_url : '';
    next[id] = fileListFromURL(url);
  }
  imageFiles.value = next;
}

function setImage(id: string, list: UploadFile[]) {
  imageFiles.value = { ...imageFiles.value, [id]: list.slice(-1) };
}

function toPicker(value: unknown) {
  if (typeof value !== 'string' || value.trim() === '') {
    return undefined;
  }
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed : undefined;
}

function setTime(row: Record<string, unknown>, key: 'end_at' | 'start_at', value: Dayjs | null) {
  row[key] = value ? value.format() : '';
}

function popupContainer() {
  return document.body;
}

async function load() {
  const data = await getCopy('campaigns');
  campaigns.value = (data.items as Record<string, unknown>[]) || [];
  syncImages(campaigns.value);
}

async function save(row: Record<string, unknown>) {
  const id = campaignID(row);
  const files = imageFiles.value[id] || [];
  if (files.some((file) => file.status === 'uploading')) {
    message.warning('图片还在上传');
    return;
  }
  if (files.some((file) => file.status === 'error')) {
    message.error('图片上传失败，请重新上传');
    return;
  }
  await updateCopy('campaigns', {
    campaign_id: row.campaign_id,
    title: row.title,
    subtitle: row.subtitle,
    badge: row.badge,
    detail_title: row.detail_title,
    detail_body: row.detail_body,
    status: row.status,
    enabled: row.enabled,
    start_at: row.start_at || '',
    end_at: row.end_at || '',
    image_url: fileListToURL(files),
  });
  message.success('已保存');
  await load();
}

async function add() {
  const id = `campaign_${Date.now().toString(36)}`;
  const data = await createCopy('campaigns', {
    campaign_id: id,
    title: '新活动',
    detail_title: '新活动',
    detail_body: '',
    status: 'ongoing',
    enabled: true,
  });
  campaigns.value = (data.items as Record<string, unknown>[]) || [];
  syncImages(campaigns.value);
  message.success('已新建');
}

onMounted(load);
</script>

<template>
  <Page
    description="开始时间和结束时间是投放时间。留空表示这一头不限制。到了结束时间，或还没到开始时间，App 活动列表不展示。点保存后生效。"
    title="活动"
  >
    <div class="mb-3">
      <Button v-if="canWrite" type="primary" @click="add">新建活动</Button>
    </div>
    <Table
      :columns="[
        { title: '编码', dataIndex: 'campaign_id', width: 150 },
        { title: '标题', dataIndex: 'title', width: 160 },
        { title: '开始时间', dataIndex: 'start_at', width: 210 },
        { title: '结束时间', dataIndex: 'end_at', width: 210 },
        { title: '活动图', dataIndex: 'image_url', width: 140 },
        { title: '详情', dataIndex: 'detail_body' },
        { title: '操作', dataIndex: 'action', width: 80 },
      ]"
      :data-source="campaigns"
      row-key="campaign_id"
      :pagination="false"
      :scroll="{ x: 1200 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'title'">
          <Input v-model:value="record.title" />
        </template>
        <template v-else-if="column.dataIndex === 'start_at'">
          <DatePicker
            show-time
            format="YYYY-MM-DD HH:mm"
            placeholder="不限制"
            :get-popup-container="popupContainer"
            :value="toPicker(record.start_at)"
            @change="(value) => setTime(record, 'start_at', value as Dayjs | null)"
          />
        </template>
        <template v-else-if="column.dataIndex === 'end_at'">
          <DatePicker
            show-time
            format="YYYY-MM-DD HH:mm"
            placeholder="不限制"
            :get-popup-container="popupContainer"
            :value="toPicker(record.end_at)"
            @change="(value) => setTime(record, 'end_at', value as Dayjs | null)"
          />
        </template>
        <template v-else-if="column.dataIndex === 'image_url'">
          <Upload
            v-bind="imageUploadProps('misc')"
            :disabled="!canWrite"
            :file-list="imageFiles[campaignID(record)] || []"
            @update:file-list="(list) => setImage(campaignID(record), list as UploadFile[])"
          >
            上传
          </Upload>
        </template>
        <template v-else-if="column.dataIndex === 'detail_body'">
          <Input.TextArea v-model:value="record.detail_body" :rows="2" />
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button v-if="canWrite" type="link" @click="save(record)">保存</Button>
        </template>
      </template>
    </Table>
  </Page>
</template>
