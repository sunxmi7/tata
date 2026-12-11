<script lang="ts" setup>
import type { UploadFile } from 'ant-design-vue';

import { onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import {
  Button,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Switch,
  Table,
  Upload,
  message,
} from 'ant-design-vue';
import dayjs, { type Dayjs } from 'dayjs';

import { fileListFromURL, fileListToURL, imageUploadProps } from '#/api/core/upload';
import { createCopy, deleteCopy, getCopy, updateCopy } from '#/api/tata';

import { hasTataWrite } from '../access';

const canWrite = hasTataWrite('content');
const campaigns = ref<Record<string, unknown>[]>([]);
const open = ref(false);
const creating = ref(false);
const saving = ref(false);
const imageFiles = ref<UploadFile[]>([]);

const placementOptions = [
  { value: 'home_popup', label: '首页提示窗' },
  { value: 'participation_slot', label: '参与活动位' },
];
const jumpOptions = [
  { value: 'web_link', label: '跳转链接' },
  { value: 'app_page', label: 'App 页面' },
];
const statusOptions = [
  { value: 'ongoing', label: '进行中' },
  { value: 'ended', label: '已结束' },
];

function emptyForm() {
  return {
    campaign_id: '',
    title: '',
    detail_body: '',
    status: 'ongoing',
    enabled: true,
    start_at: '',
    end_at: '',
    placement: 'home_popup',
    jump_type: 'web_link',
    web_url: '',
    ios_page: '',
    android_page: '',
    participation_method: '',
    participation_condition: '',
    reward_text: '',
    validity_text: '',
  };
}

const form = ref(emptyForm());

function textOf(value: unknown) {
  return typeof value === 'string' ? value : '';
}

function placementLabel(value: unknown) {
  return placementOptions.find((item) => item.value === value)?.label || '首页提示窗';
}

function jumpLabel(row: Record<string, unknown>) {
  if (row.jump_type === 'app_page') {
    const ios = textOf(row.ios_page) || '未填';
    const android = textOf(row.android_page) || '未填';
    return `App 页面 · iOS ${ios} / Android ${android}`;
  }
  return textOf(row.web_url) ? `跳转链接 · ${textOf(row.web_url)}` : '跳转链接 · 未填';
}

function timeLabel(value: unknown) {
  if (typeof value !== 'string' || value.trim() === '') {
    return '不限制';
  }
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed.format('YYYY-MM-DD HH:mm') : value;
}

function toPicker(value: string) {
  if (!value.trim()) {
    return undefined;
  }
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed : undefined;
}

function setTime(key: 'end_at' | 'start_at', value: Dayjs | null) {
  form.value[key] = value ? value.format() : '';
}

function popupContainer() {
  return document.body;
}

async function load() {
  const data = await getCopy('campaigns');
  campaigns.value = (data.items as Record<string, unknown>[]) || [];
}

function openCreate() {
  creating.value = true;
  form.value = { ...emptyForm(), campaign_id: `campaign_${Date.now().toString(36)}` };
  imageFiles.value = [];
  open.value = true;
}

function openEdit(row: Record<string, unknown>) {
  creating.value = false;
  form.value = {
    campaign_id: textOf(row.campaign_id),
    title: textOf(row.title),
    detail_body: textOf(row.detail_body),
    status: textOf(row.status) || 'ongoing',
    enabled: row.enabled !== false,
    start_at: textOf(row.start_at),
    end_at: textOf(row.end_at),
    placement: textOf(row.placement) || 'home_popup',
    jump_type: textOf(row.jump_type) || 'web_link',
    web_url: textOf(row.web_url),
    ios_page: textOf(row.ios_page),
    android_page: textOf(row.android_page),
    participation_method: textOf(row.participation_method),
    participation_condition: textOf(row.participation_condition),
    reward_text: textOf(row.reward_text),
    validity_text: textOf(row.validity_text),
  };
  imageFiles.value = fileListFromURL(textOf(row.image_url));
  open.value = true;
}

async function save() {
  if (!form.value.title.trim()) {
    message.warning('请填写标题');
    return Promise.reject(new Error('title'));
  }
  if (imageFiles.value.some((file) => file.status === 'uploading')) {
    message.warning('图片还在上传');
    return Promise.reject(new Error('uploading'));
  }
  if (imageFiles.value.some((file) => file.status === 'error')) {
    message.error('图片上传失败，请重新上传');
    return Promise.reject(new Error('upload'));
  }
  const body = {
    campaign_id: form.value.campaign_id,
    title: form.value.title.trim(),
    detail_title: form.value.title.trim(),
    detail_body: form.value.detail_body,
    status: form.value.status,
    enabled: form.value.enabled,
    start_at: form.value.start_at || '',
    end_at: form.value.end_at || '',
    image_url: fileListToURL(imageFiles.value),
    placement: form.value.placement,
    jump_type: form.value.jump_type,
    web_url: form.value.jump_type === 'app_page' ? '' : form.value.web_url,
    ios_page: form.value.jump_type === 'web_link' ? '' : form.value.ios_page,
    android_page: form.value.jump_type === 'web_link' ? '' : form.value.android_page,
    participation_method: form.value.participation_method,
    participation_condition: form.value.participation_condition,
    reward_text: form.value.reward_text,
    validity_text: form.value.validity_text,
  };
  saving.value = true;
  try {
    const data = creating.value
      ? await createCopy('campaigns', body)
      : await updateCopy('campaigns', body);
    campaigns.value = (data.items as Record<string, unknown>[]) || [];
    message.success(creating.value ? '已新建' : '已保存');
    open.value = false;
  } finally {
    saving.value = false;
  }
}

async function remove(row: Record<string, unknown>) {
  const data = await deleteCopy('campaigns', String(row.campaign_id));
  campaigns.value = (data.items as Record<string, unknown>[]) || [];
  message.success('已删除');
}

onMounted(load);
</script>

<template>
  <Page
    description="类型分首页提示窗和参与活动位。参与活动位同时只能有一条。跳转链接两端共用一个网址；App 页面跳转要分别填 iOS 和 Android 的页面名。参与方式、条件、奖励、有效期只在详情里展示。"
    title="活动"
  >
    <div class="mb-3">
      <Button v-if="canWrite" type="primary" @click="openCreate">新建活动</Button>
    </div>
    <Table
      :columns="[
        { title: '编码', dataIndex: 'campaign_id', width: 180 },
        { title: '标题', dataIndex: 'title' },
        { title: '类型', dataIndex: 'placement', width: 140 },
        { title: '跳转', dataIndex: 'jump_type' },
        { title: '时间', dataIndex: 'start_at', width: 280 },
        { title: '操作', dataIndex: 'action', width: 140 },
      ]"
      :data-source="campaigns"
      row-key="campaign_id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'placement'">
          {{ placementLabel(record.placement) }}
        </template>
        <template v-else-if="column.dataIndex === 'jump_type'">
          {{ jumpLabel(record) }}
        </template>
        <template v-else-if="column.dataIndex === 'start_at'">
          {{ timeLabel(record.start_at) }} 至 {{ timeLabel(record.end_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button v-if="canWrite" type="link" @click="openEdit(record)">编辑</Button>
          <Popconfirm v-if="canWrite" title="删除这个活动？" @confirm="remove(record)">
            <Button danger type="link">删除</Button>
          </Popconfirm>
        </template>
      </template>
    </Table>
    <Modal
      v-model:open="open"
      :body-style="{ maxHeight: '70vh', overflowY: 'auto' }"
      :confirm-loading="saving"
      :title="creating ? '新建活动' : '编辑活动'"
      width="640px"
      @ok="save"
    >
      <Form layout="vertical">
        <Form.Item label="编码">
          <Input v-model:value="form.campaign_id" disabled />
        </Form.Item>
        <Form.Item label="标题" required>
          <Input v-model:value="form.title" />
        </Form.Item>
        <Form.Item label="类型">
          <Select v-model:value="form.placement" :options="placementOptions" />
        </Form.Item>
        <Form.Item label="状态">
          <Select v-model:value="form.status" :options="statusOptions" />
        </Form.Item>
        <Form.Item label="开始时间">
          <DatePicker
            show-time
            format="YYYY-MM-DD HH:mm"
            placeholder="不限制"
            :get-popup-container="popupContainer"
            :value="toPicker(form.start_at)"
            @change="(value) => setTime('start_at', value as Dayjs | null)"
          />
        </Form.Item>
        <Form.Item label="结束时间">
          <DatePicker
            show-time
            format="YYYY-MM-DD HH:mm"
            placeholder="不限制"
            :get-popup-container="popupContainer"
            :value="toPicker(form.end_at)"
            @change="(value) => setTime('end_at', value as Dayjs | null)"
          />
        </Form.Item>
        <Form.Item label="跳转">
          <Select v-model:value="form.jump_type" :options="jumpOptions" />
        </Form.Item>
        <Form.Item v-if="form.jump_type !== 'app_page'" label="网址">
          <Input v-model:value="form.web_url" placeholder="两端共用，留空表示不跳转" />
        </Form.Item>
        <div v-else class="grid grid-cols-2 gap-x-4">
          <Form.Item label="iOS 页面">
            <Input v-model:value="form.ios_page" placeholder="页面名" />
          </Form.Item>
          <Form.Item label="Android 页面">
            <Input v-model:value="form.android_page" placeholder="页面名" />
          </Form.Item>
        </div>
        <Form.Item label="活动图">
          <Upload
            v-bind="imageUploadProps('misc')"
            :file-list="imageFiles"
            @update:file-list="(list) => (imageFiles = (list as UploadFile[]).slice(-1))"
          >
            上传
          </Upload>
        </Form.Item>
        <Form.Item label="详情">
          <Input.TextArea v-model:value="form.detail_body" :rows="3" />
        </Form.Item>
        <Form.Item label="参与方式">
          <Input v-model:value="form.participation_method" placeholder="只展示，可留空" />
        </Form.Item>
        <Form.Item label="参与条件">
          <Input v-model:value="form.participation_condition" placeholder="只展示，可留空" />
        </Form.Item>
        <Form.Item label="奖励">
          <Input v-model:value="form.reward_text" placeholder="只展示，可留空" />
        </Form.Item>
        <Form.Item label="有效期">
          <Input v-model:value="form.validity_text" placeholder="只展示，可留空" />
        </Form.Item>
        <Form.Item label="启用">
          <Switch v-model:checked="form.enabled" />
        </Form.Item>
      </Form>
    </Modal>
  </Page>
</template>
