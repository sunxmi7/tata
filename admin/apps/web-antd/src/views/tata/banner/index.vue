<script lang="ts" setup>
import type { UploadFile } from 'ant-design-vue';

import type { Banner } from '#/api/tata';

import { onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Switch,
  Table,
  Tag,
  Upload,
  message,
} from 'ant-design-vue';

import { fileListFromURL, fileListToURL, imageUploadProps } from '#/api/core/upload';
import { createBanner, getCopy, listBanners, updateBanner } from '#/api/tata';

import { hasTataWrite } from '../access';
import { formatChinaTime } from '../format-china-time';

const rows = ref<Banner[]>([]);
const homeCampaigns = ref<Record<string, any>[]>([]);
const open = ref(false);
const editingId = ref<number | null>(null);
const form = ref({
  copy: '',
  start_at: '2026-01-01T00:00:00+08:00',
  end_at: '2027-01-01T00:00:00+08:00',
  priority: 10,
  target: '',
  enabled: true,
  image_url: '',
  frequency: 'every_enter',
  daily_times: 1,
  campaign_id: '',
  button_zh_hant: '',
  button_en: '',
  button_ja: '',
  button_ko: '',
});
const imageFiles = ref<UploadFile[]>([]);

function setImageFiles(list: UploadFile[]) {
  imageFiles.value = list.slice(-1);
}

async function load() {
  const [banners, campaigns] = await Promise.all([listBanners(), getCopy('campaigns')]);
  rows.value = banners;
  homeCampaigns.value = ((campaigns.items as Record<string, any>[]) || []).filter(
    (item) => item.placement === 'home_popup',
  );
}

function openCreate() {
  editingId.value = null;
  form.value = {
    copy: '',
    start_at: '2026-01-01T00:00:00+08:00',
    end_at: '2027-01-01T00:00:00+08:00',
    priority: 10,
    target: '',
    enabled: true,
    image_url: '',
    frequency: 'every_enter',
    daily_times: 1,
    campaign_id: '',
    button_zh_hant: '',
    button_en: '',
    button_ja: '',
    button_ko: '',
  };
  imageFiles.value = [];
  open.value = true;
}

function openEdit(row: Banner) {
  editingId.value = row.id;
  form.value = {
    copy: row.copy,
    start_at: row.start_at,
    end_at: row.end_at,
    priority: row.priority,
    target: row.target || '',
    enabled: row.enabled !== false,
    image_url: row.image_url || '',
    frequency: row.frequency === 'daily_once' ? 'daily_once' : 'every_enter',
    daily_times: row.daily_times || 1,
    campaign_id: row.campaign_id || '',
    button_zh_hant: row.button_zh_hant || '',
    button_en: row.button_en || '',
    button_ja: row.button_ja || '',
    button_ko: row.button_ko || '',
  };
  imageFiles.value = fileListFromURL(row.image_url);
  open.value = true;
}

async function save() {
  if (imageFiles.value.some((file) => file.status === 'uploading')) {
    message.warning('图片还在上传');
    return;
  }
  if (imageFiles.value.some((file) => file.status === 'error')) {
    message.error('图片上传失败，请重新上传');
    return;
  }
  const times = Number(form.value.daily_times);
  if (form.value.frequency === 'daily_once' && (!Number.isInteger(times) || times < 1 || times > 99)) {
    message.warning('每天弹出次数请填 1 到 99');
    return;
  }
  const body = {
    ...form.value,
    frequency: form.value.frequency === 'daily_once' ? 'daily_once' : 'every_enter',
    daily_times: form.value.frequency === 'daily_once' ? times : 1,
    image_url: fileListToURL(imageFiles.value),
  };
  if (editingId.value) {
    await updateBanner(editingId.value, body);
  } else {
    await createBanner(body);
  }
  message.success('已保存');
  open.value = false;
  await load();
}

async function toggleEnabled(row: Banner, enabled: boolean) {
  await updateBanner(row.id, {
    copy: row.copy,
    start_at: row.start_at,
    end_at: row.end_at,
    priority: row.priority,
    target: row.target || '',
    image_url: row.image_url || '',
    frequency: row.frequency === 'daily_once' ? 'daily_once' : 'every_enter',
    daily_times: row.daily_times || 1,
    campaign_id: row.campaign_id || '',
    button_zh_hant: row.button_zh_hant || '',
    button_en: row.button_en || '',
    button_ja: row.button_ja || '',
    button_ko: row.button_ko || '',
    enabled,
  });
  message.success(enabled ? '已启用' : '已下架');
  await load();
}

onMounted(load);
</script>

<template>
  <Page
    description="挂上首页提示窗活动后，图片、跳转和时间跟活动走。按钮文案按语言填写，没填的语言用简体。可以每次进入都弹，也可以改成每天弹指定次数。"
    title="首页提示窗"
  >
    <template #extra>
      <Button v-if="hasTataWrite('content')" type="primary" @click="openCreate">新建</Button>
    </template>
    <Table
      :columns="[
        { title: '文案', dataIndex: 'copy' },
        { title: '展示', dataIndex: 'frequency', width: 120 },
        { title: '优先级', dataIndex: 'priority', width: 90 },
        { title: '开始', dataIndex: 'start_at', width: 200 },
        { title: '结束', dataIndex: 'end_at', width: 200 },
        { title: '启停', dataIndex: 'enabled', width: 90 },
        { title: '操作', dataIndex: 'action', width: 90 },
      ]"
      :data-source="rows"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'start_at'">
          {{ formatChinaTime(record.start_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'end_at'">
          {{ formatChinaTime(record.end_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'frequency'">
          {{ record.frequency === 'daily_once' ? `每天 ${record.daily_times || 1} 次` : '每次进入' }}
        </template>
        <template v-else-if="column.dataIndex === 'enabled'">
          <Switch
            v-if="hasTataWrite('content')"
            :checked="record.enabled !== false"
            @change="(v: any) => toggleEnabled(record as Banner, !!v)"
          />
          <Tag v-else :color="record.enabled !== false ? 'green' : 'default'">
            {{ record.enabled !== false ? '启用' : '下架' }}
          </Tag>
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button v-if="hasTataWrite('content')" type="link" @click="openEdit(record as Banner)">
            编辑
          </Button>
        </template>
      </template>
    </Table>
    <Modal
      v-model:open="open"
      :title="editingId ? '编辑提示窗' : '新建提示窗'"
      @ok="save"
    >
      <Form layout="vertical">
        <Form.Item label="首页活动">
          <Select
            v-model:value="form.campaign_id"
            allow-clear
            placeholder="不挂活动则沿用原来的图和跳转"
            :options="homeCampaigns.map((item) => ({ value: item.campaign_id, label: item.title || item.campaign_id }))"
          />
        </Form.Item>
        <Form.Item label="简体按钮"><Input v-model:value="form.copy" /></Form.Item>
        <Form.Item label="繁体按钮"><Input v-model:value="form.button_zh_hant" placeholder="不填则用简体" /></Form.Item>
        <Form.Item label="英语按钮"><Input v-model:value="form.button_en" placeholder="不填则用简体" /></Form.Item>
        <Form.Item label="日语按钮"><Input v-model:value="form.button_ja" placeholder="不填则用简体" /></Form.Item>
        <Form.Item label="韩语按钮"><Input v-model:value="form.button_ko" placeholder="不填则用简体" /></Form.Item>
        <Form.Item v-if="!form.campaign_id" label="开始"><Input v-model:value="form.start_at" /></Form.Item>
        <Form.Item v-if="!form.campaign_id" label="结束"><Input v-model:value="form.end_at" /></Form.Item>
        <Form.Item label="优先级"><InputNumber v-model:value="form.priority" /></Form.Item>
        <Form.Item v-if="!form.campaign_id" label="跳转"><Input v-model:value="form.target" /></Form.Item>
        <Form.Item v-if="!form.campaign_id" label="弹窗图" extra="点上传选图片。删掉图片再保存，App 不再展示。">
          <Upload
            v-bind="imageUploadProps('misc')"
            :file-list="imageFiles"
            @update:file-list="(list) => setImageFiles(list as UploadFile[])"
          >
            上传
          </Upload>
        </Form.Item>
        <Form.Item label="展示方式">
          <Select
            v-model:value="form.frequency"
            :options="[
              { value: 'every_enter', label: '每次进入' },
              { value: 'daily_once', label: '每天按次数' },
            ]"
          />
        </Form.Item>
        <Form.Item v-if="form.frequency === 'daily_once'" label="每天弹出次数">
          <InputNumber v-model:value="form.daily_times" :min="1" :max="99" :precision="0" />
        </Form.Item>
        <Form.Item label="启用"><Switch v-model:checked="form.enabled" /></Form.Item>
      </Form>
    </Modal>
  </Page>
</template>
