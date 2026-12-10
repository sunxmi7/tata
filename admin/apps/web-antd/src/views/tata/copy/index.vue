<script lang="ts" setup>
import type { UploadFile } from 'ant-design-vue';

import { onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, Form, Input, InputNumber, Popconfirm, Table, Tabs, Upload, message } from 'ant-design-vue';

import { fileListFromURL, fileListToURL, imageUploadProps } from '#/api/core/upload';
import { createCopy, deleteCopy, getCopy, updateCopy } from '#/api/tata';

import { hasTataWrite } from '../access';

const canWrite = hasTataWrite('content');
const year = ref(new Date().getFullYear());
const yearly = ref<Record<string, unknown>>({});
const cards = ref<Record<string, unknown>[]>([]);
const helpCategories = ref<Record<string, any>[]>([]);
const contactFiles = ref<UploadFile[]>([]);
const saving = ref(false);

async function loadYearly() {
  yearly.value = await getCopy('yearly', year.value);
}

async function loadCards() {
  const data = await getCopy('cards');
  cards.value = (data.items as Record<string, unknown>[]) || [];
}

async function loadHelp() {
  const data = await getCopy('help');
  helpCategories.value = (data.categories as Record<string, any>[]) || [];
}

function setHelp(data: Record<string, unknown>) {
  helpCategories.value = (data.categories as Record<string, any>[]) || [];
}

function contactURL(data: Record<string, unknown>) {
  return typeof data.wechat_qr_url === 'string' ? data.wechat_qr_url : '';
}

async function loadContact() {
  const data = await getCopy('contact');
  contactFiles.value = fileListFromURL(contactURL(data));
}

function setContactFiles(list: UploadFile[]) {
  contactFiles.value = list.slice(-1);
}

async function saveContact() {
  if (contactFiles.value.some((file) => file.status === 'uploading')) {
    message.warning('图片还在上传');
    return;
  }
  if (contactFiles.value.some((file) => file.status === 'error')) {
    message.error('图片上传失败，请重新上传');
    return;
  }
  saving.value = true;
  try {
    const data = await updateCopy('contact', {
      wechat_qr_url: fileListToURL(contactFiles.value),
    });
    contactFiles.value = fileListFromURL(contactURL(data));
    message.success('已保存微信二维码');
  } finally {
    saving.value = false;
  }
}

async function saveYearly() {
  saving.value = true;
  try {
    const sections = ((yearly.value.sections as Record<string, unknown>[]) || []).map((row) => ({
      key: row.key,
      body: row.body ?? '',
    }));
    yearly.value = await updateCopy('yearly', { year: year.value, sections });
    message.success('已保存年运正文');
  } finally {
    saving.value = false;
  }
}

async function saveCard(row: Record<string, unknown>) {
  const data = await updateCopy('cards', {
    card_name: row.card_name,
    yi: row.yi ?? '',
  });
  cards.value = (data.items as Record<string, unknown>[]) || [];
  message.success('已保存');
}

async function saveHelpCategory(cat: Record<string, any>) {
  const data = await updateCopy('help', {
    category_id: cat.category_id,
    category_title: cat.title,
    sort_order: cat.sort_order,
  });
  setHelp(data);
  message.success('已保存分类');
}

async function saveHelp(cat: Record<string, any>, row: Record<string, any>) {
  const data = await updateCopy('help', {
    article_id: row.article_id,
    category_id: cat.category_id,
    title: row.title,
    body: row.body,
    sort_order: row.sort_order,
  });
  setHelp(data);
  message.success('已保存');
}

async function addHelp(cat: Record<string, any>) {
  const data = await createCopy('help', {
    category_id: cat.category_id,
    title: '新问题',
    body: '',
  });
  setHelp(data);
  message.success('已新建');
}

async function removeHelp(row: Record<string, any>) {
  const data = await deleteCopy('help', String(row.article_id));
  setHelp(data);
  message.success('已删除');
}

onMounted(async () => {
  await Promise.all([loadYearly(), loadCards(), loadHelp(), loadContact()]);
});
</script>

<template>
  <Page
    description="年运正文、今日一牌「宜」、帮助和联系我们。活动、弹窗在旁边的菜单。单牌文案在「牌目录」。"
    title="配置文案"
  >
    <Tabs>
      <Tabs.TabPane key="yearly" tab="年运正文">
        <div class="mb-4 flex items-center gap-2">
          <InputNumber v-model:value="year" :min="2000" :max="2100" @change="loadYearly" />
          <Button v-if="canWrite" type="primary" :loading="saving" @click="saveYearly">保存</Button>
        </div>
        <Form layout="vertical">
          <Form.Item
            v-for="row in (yearly.sections as Record<string, unknown>[]) || []"
            :key="String(row.key)"
            :label="String(row.title)"
          >
            <Input.TextArea v-model:value="row.body" :rows="4" placeholder="空表示未定稿" />
          </Form.Item>
        </Form>
      </Tabs.TabPane>
      <Tabs.TabPane key="cards" tab="今日一牌宜">
        <Table
          :columns="[
            { title: '牌', dataIndex: 'card_name', width: 140 },
            { title: '宜', dataIndex: 'yi' },
            { title: '操作', dataIndex: 'action', width: 80 },
          ]"
          :data-source="cards"
          row-key="card_name"
          :pagination="false"
          :scroll="{ y: 480 }"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.dataIndex === 'yi'">
              <Input v-model:value="record.yi" placeholder="空则首页不展示" />
            </template>
            <template v-else-if="column.dataIndex === 'action'">
              <Button v-if="canWrite" type="link" @click="saveCard(record)">保存</Button>
            </template>
          </template>
        </Table>
      </Tabs.TabPane>
      <Tabs.TabPane key="help" tab="帮助">
        <div v-for="cat in helpCategories" :key="cat.category_id" class="mb-6">
          <div class="mb-3 flex flex-wrap items-center gap-2">
            <Input v-model:value="cat.title" class="max-w-xs" />
            <InputNumber v-model:value="cat.sort_order" :min="0" />
            <Button v-if="canWrite" @click="saveHelpCategory(cat)">保存分类</Button>
            <Button v-if="canWrite" type="primary" @click="addHelp(cat)">新建问题</Button>
          </div>
          <div
            v-for="row in cat.articles"
            :key="row.article_id"
            class="mb-3 rounded border border-gray-200 p-3"
          >
            <div class="mb-2 flex flex-wrap items-center gap-2">
              <Input v-model:value="row.title" class="min-w-64 flex-1" />
              <InputNumber v-model:value="row.sort_order" :min="0" />
              <span class="text-xs text-gray-500">{{ row.body_status === 'ready' ? '已定稿' : '待确认' }}</span>
              <Button v-if="canWrite" type="link" @click="saveHelp(cat, row)">保存</Button>
              <Popconfirm v-if="canWrite" title="删除这道问题？" @confirm="removeHelp(row)">
                <Button danger type="link">删除</Button>
              </Popconfirm>
            </div>
            <Input.TextArea v-model:value="row.body" :rows="4" />
          </div>
        </div>
      </Tabs.TabPane>
      <Tabs.TabPane key="contact" tab="联系我们">
        <Form layout="vertical" class="max-w-xl">
          <Form.Item label="微信二维码" extra="上传后点保存。删掉图片再保存，App 不再展示。">
            <Upload
              v-bind="imageUploadProps('misc')"
              :disabled="!canWrite"
              :file-list="contactFiles"
              @update:file-list="(list) => setContactFiles(list as UploadFile[])"
            >
              上传
            </Upload>
          </Form.Item>
          <Button v-if="canWrite" type="primary" :loading="saving" @click="saveContact">保存</Button>
        </Form>
      </Tabs.TabPane>
    </Tabs>
  </Page>
</template>
