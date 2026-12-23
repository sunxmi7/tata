<script lang="ts" setup>
import type { Binding, Vendor } from '#/api/tata';

import { computed, onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, Card, Form, Input, InputNumber, Modal, Select, Switch, Table, Tag, message } from 'ant-design-vue';

import {
  createVendor,
  getVendorPrices,
  listBindings,
  listVendors,
  probeVendor,
  putBinding,
  putVendorPrices,
  updateVendor,
} from '#/api/tata';

import { hasTataWrite } from '../access';

import {
  modelSelectOptions,
  modelSelectPlaceholder,
  nextModelAfterVendorChange,
  resolveBindForm,
  vendorSelectOptions,
} from './bind-form';

const tasks = [
  { label: '问题检测', value: 'detect' },
  { label: '问题改写', value: 'rewrite' },
  { label: '牌阵推荐', value: 'recommend' },
  { label: '解读', value: 'interpret' },
  { label: '塔罗师', value: 'tarotist' },
];
const taskLabelByValue = Object.fromEntries(tasks.map((item) => [item.value, item.label]));

const vendors = ref<Vendor[]>([]);
const bindings = ref<Binding[]>([]);
const open = ref(false);
const editingId = ref<number | null>(null);
const form = ref(emptyVendorForm());
const modelRows = ref<Array<{ model_name: string; thinking: boolean }>>([]);
const priceRows = ref<
  Array<{
    model_name: string;
    input_yuan: number | null;
    cache_yuan: number | null;
    output_yuan: number | null;
  }>
>([]);

function isBailianBase(raw: string) {
  try {
    const host = new URL(raw.trim()).hostname.toLowerCase();
    return (
      host === 'dashscope.aliyuncs.com' ||
      host === 'dashscope-intl.aliyuncs.com' ||
      host.endsWith('.maas.aliyuncs.com')
    );
  } catch {
    return false;
  }
}

const bailianForm = computed(() => isBailianBase(form.value.base_url));

function emptyVendorForm() {
  return {
    name: 'DeepSeek Flash',
    base_url: 'https://api.deepseek.com',
    api_key: '',
    models: 'deepseek-flash',
    timeout_sec: 60,
    enabled: false,
  };
}

function modelNamesFromForm() {
  return form.value.models
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean);
}

function syncModelRows(thinking: Record<string, boolean> = {}) {
  const fromForm = new Map(modelRows.value.map((row) => [row.model_name, row]));
  modelRows.value = modelNamesFromForm().map((name) => {
    const draft = fromForm.get(name);
    if (draft) {
      return { ...draft, model_name: name };
    }
    return { model_name: name, thinking: thinking[name] === true };
  });
}

function setThinking(name: string, on: boolean) {
  const row = modelRows.value.find((item) => item.model_name === name);
  if (row) {
    row.thinking = on;
  }
}

function syncPriceRows(existing?: Array<{ model_name: string; input_per_mtok_minor: number | null; cache_hit_per_mtok_minor: number | null; output_per_mtok_minor: number | null }>) {
  const fromApi = new Map((existing ?? []).map((row) => [row.model_name, row]));
  const fromForm = new Map(priceRows.value.map((row) => [row.model_name, row]));
  priceRows.value = modelNamesFromForm().map((name) => {
    const draft = fromForm.get(name);
    if (draft) {
      return { ...draft, model_name: name };
    }
    const row = fromApi.get(name);
    return {
      model_name: name,
      input_yuan: row?.input_per_mtok_minor == null ? null : row.input_per_mtok_minor / 1_000_000,
      cache_yuan: row?.cache_hit_per_mtok_minor == null ? null : row.cache_hit_per_mtok_minor / 1_000_000,
      output_yuan: row?.output_per_mtok_minor == null ? null : row.output_per_mtok_minor / 1_000_000,
    };
  });
}

function syncRows(thinking: Record<string, boolean> = {}) {
  syncModelRows(thinking);
  syncPriceRows();
}

function openCreate() {
  editingId.value = null;
  form.value = emptyVendorForm();
  modelRows.value = [];
  priceRows.value = [];
  syncRows();
  open.value = true;
}

async function openEdit(record: Vendor) {
  editingId.value = record.id;
  form.value = {
    name: record.name,
    base_url: record.base_url,
    api_key: '',
    models: Array.isArray(record.models) ? record.models.join(',') : String(record.models ?? ''),
    timeout_sec: record.timeout_sec ?? 60,
    enabled: record.enabled,
  };
  modelRows.value = [];
  priceRows.value = [];
  open.value = true;
  syncModelRows(record.model_thinking ?? {});
  try {
    const prices = await getVendorPrices(record.id);
    syncPriceRows(prices);
  } catch {
    syncPriceRows();
  }
}
const bind = ref({ task: 'interpret', vendor_id: undefined as number | undefined, model: '' });

const vendorNameById = computed(() => {
  const map = new Map<number, string>();
  for (const vendor of vendors.value) {
    map.set(vendor.id, vendor.name);
  }
  return map;
});

const selectedVendor = computed(() =>
  vendors.value.find((item) => item.id === bind.value.vendor_id),
);

const vendorOptions = computed(() => vendorSelectOptions(vendors.value));

const modelOptions = computed(() =>
  modelSelectOptions(selectedVendor.value, bind.value.model ?? ''),
);

const modelPlaceholder = computed(() =>
  modelSelectPlaceholder(bind.value.vendor_id, selectedVendor.value),
);

function vendorLabel(id?: number) {
  if (id === undefined || id === null) return '—';
  const name = vendorNameById.value.get(id);
  return name ? `${name} (#${id})` : `#${id}`;
}

function taskLabel(task: string) {
  return taskLabelByValue[task] ?? task;
}

function applyBinding(task: string) {
  bind.value = resolveBindForm(task, bindings.value);
}

function onTaskChange(task: string) {
  applyBinding(task);
}

function onVendorChange(value?: number | null) {
  bind.value.vendor_id = value ?? undefined;
  bind.value.model = nextModelAfterVendorChange(selectedVendor.value, bind.value.model ?? '');
}

function bindingRowProps(record: Binding) {
  return {
    onClick: () => {
      if (!canWrite()) return;
      applyBinding(record.task);
    },
    style: { cursor: canWrite() ? 'pointer' : undefined },
  };
}

function bindingRowClassName(record: Binding) {
  return record.task === bind.value.task ? 'ant-table-row-selected' : '';
}

async function load() {
  vendors.value = await listVendors();
  bindings.value = await listBindings();
}

function canWrite() {
  return hasTataWrite('ai');
}
async function save() {
  const models = modelNamesFromForm();
  const payload = {
    name: form.value.name,
    base_url: form.value.base_url,
    api_key: form.value.api_key,
    models,
    model_thinking: bailianForm.value
      ? Object.fromEntries(modelRows.value.filter((row) => row.thinking).map((row) => [row.model_name, true]))
      : {},
    timeout_sec: form.value.timeout_sec,
    enabled: form.value.enabled,
  };
  let vendorId = editingId.value;
  if (vendorId) {
    await updateVendor(vendorId, payload);
  } else {
    const created = await createVendor(payload);
    vendorId = created.id;
    bind.value.vendor_id = created.id;
    bind.value.model = '';
  }
  const priced = priceRows.value.filter(
    (row) => models.includes(row.model_name) && row.input_yuan != null && row.output_yuan != null,
  );
  if (priced.length > 0 && vendorId) {
    await putVendorPrices(
      vendorId,
      priced.map((row) => ({
        model_name: row.model_name,
        currency: 'CNY',
        input_per_mtok_minor: Math.round((row.input_yuan as number) * 1_000_000),
        cache_hit_per_mtok_minor:
          row.cache_yuan == null ? null : Math.round(row.cache_yuan * 1_000_000),
        output_per_mtok_minor: Math.round((row.output_yuan as number) * 1_000_000),
      })),
    );
  }
  message.success(form.value.enabled ? '已保存，并应用到全部调用' : '已保存，密钥不会回显');
  open.value = false;
  await load();
  if (form.value.enabled) {
    applyBinding(bind.value.task);
  }
}
async function bindTask() {
  if (!bind.value.vendor_id) {
    message.warning('请选择供应商');
    return;
  }
  const model = (bind.value.model ?? '').trim();
  if (!model) {
    message.warning('请选择模型');
    return;
  }
  await putBinding(bind.value.task, { vendor_id: bind.value.vendor_id, model });
  message.success('绑定已更新');
  await load();
  applyBinding(bind.value.task);
}
async function probe(id: number) {
  await probeVendor(id);
  message.success('连通');
}
onMounted(async () => {
  await load();
  applyBinding(bind.value.task);
});
</script>

<template>
  <Page description="密钥保存后不明文回显。可按模型配置高档单价（元/百万 token），落库时按该价算成本，不区分峰谷时段。地址是阿里百炼时，每个模型可以单独开思考，默认关闭。App 解读使用 interpret 绑定。" title="模型供应商">
    <template #extra>
      <Button v-if="canWrite()" type="primary" @click="openCreate">新建</Button>
    </template>
    <Table
      :columns="[
        { title: '名称', dataIndex: 'name' },
        { title: '地址', dataIndex: 'base_url' },
        { title: '密钥', dataIndex: 'api_key_set' },
        { title: '启用', dataIndex: 'enabled' },
        { title: '操作', dataIndex: 'action' },
      ]"
      :data-source="vendors"
      row-key="id"
      :pagination="false"
      :locale="{ emptyText: '暂无供应商' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'api_key_set'">{{ record.api_key_set ? '已设置' : '未设置' }}</template>
        <Tag v-else-if="column.dataIndex === 'enabled'" :color="record.enabled ? 'green' : 'default'">
          {{ record.enabled ? '启用' : '停用' }}
        </Tag>
        <template v-else-if="column.dataIndex === 'action' && canWrite()">
          <Button type="link" @click="openEdit(record as Vendor)">编辑</Button>
          <Button type="link" @click="probe(record.id)">探测</Button>
        </template>
      </template>
    </Table>
    <Card class="mt-4" title="调用绑定">
      <Table
        class="bind-table"
        :columns="[
          { title: '调用', dataIndex: 'task' },
          { title: '供应商', dataIndex: 'vendor_id' },
          { title: '模型', dataIndex: 'model' },
        ]"
        :custom-row="bindingRowProps"
        :data-source="bindings"
        :pagination="false"
        :row-class-name="bindingRowClassName"
        row-key="task"
        :locale="{ emptyText: '暂无绑定' }"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'task'">{{ taskLabel(record.task) }}</template>
          <template v-else-if="column.dataIndex === 'vendor_id'">{{ vendorLabel(record.vendor_id) }}</template>
          <template v-else-if="column.dataIndex === 'model'">{{ record.model || '—' }}</template>
        </template>
      </Table>
      <!--
        Spacing must live outside <Form>. Ant Design's unlayered
        `.ant-form { margin: 0 }` zeros Tailwind mt-* on the form root
        (computed margin stays 0 even when class="mt-4" is present).
      -->
      <div v-if="canWrite()" class="bind-form-bar">
        <Form class="bind-form" layout="inline">
          <Form.Item label="调用">
            <Select
              v-model:value="bind.task"
              :options="tasks"
              placeholder="选择调用"
              style="width: 160px"
              @change="onTaskChange"
            />
          </Form.Item>
          <Form.Item label="供应商">
            <Select
              v-model:value="bind.vendor_id"
              :options="vendorOptions"
              allow-clear
              placeholder="选择供应商"
              style="min-width: 200px; width: 220px"
              @change="onVendorChange"
            />
          </Form.Item>
          <Form.Item label="模型">
            <Select
              v-model:value="bind.model"
              :disabled="bind.vendor_id == null || modelOptions.length === 0"
              :options="modelOptions"
              allow-clear
              :placeholder="modelPlaceholder"
              style="min-width: 200px; width: 220px"
            />
          </Form.Item>
          <Form.Item>
            <Button type="primary" @click="bindTask">绑定</Button>
          </Form.Item>
        </Form>
      </div>
    </Card>
    <Modal v-model:open="open" :title="editingId ? '编辑供应商' : '新建供应商'" width="720" @ok="save">
      <Form layout="vertical">
        <Form.Item label="名称"><Input v-model:value="form.name" /></Form.Item>
        <Form.Item label="Base URL"><Input v-model:value="form.base_url" /></Form.Item>
        <Form.Item label="密钥">
          <Input.Password
            v-model:value="form.api_key"
            :placeholder="editingId ? '留空则不改已有密钥' : '稍后填入 DeepSeek API Key'"
          />
        </Form.Item>
        <Form.Item label="模型，逗号分隔">
          <Input v-model:value="form.models" @blur="syncRows()" />
        </Form.Item>
        <Form.Item label="启用"><Switch v-model:checked="form.enabled" /></Form.Item>
        <Form.Item label="模型单价（元 / 百万 token）">
          <p class="mb-2 text-xs text-gray-500">按该模型最高档计费，不区分时段。输入、输出都填才保存；缓存命中可空，空则按输入价。</p>
          <Table
            :columns="[
              { title: '模型', dataIndex: 'model_name', width: 160 },
              { title: '输入', dataIndex: 'input_yuan', width: 120 },
              { title: '缓存命中', dataIndex: 'cache_yuan', width: 120 },
              { title: '输出', dataIndex: 'output_yuan', width: 120 },
            ]"
            :data-source="priceRows"
            :pagination="false"
            row-key="model_name"
            size="small"
            :locale="{ emptyText: '先填写模型名' }"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.dataIndex === 'input_yuan'">
                <InputNumber v-model:value="record.input_yuan" :min="0" :step="0.01" style="width: 100%" />
              </template>
              <template v-else-if="column.dataIndex === 'cache_yuan'">
                <InputNumber v-model:value="record.cache_yuan" :min="0" :step="0.01" style="width: 100%" />
              </template>
              <template v-else-if="column.dataIndex === 'output_yuan'">
                <InputNumber v-model:value="record.output_yuan" :min="0" :step="0.01" style="width: 100%" />
              </template>
            </template>
          </Table>
        </Form.Item>
        <Form.Item v-if="bailianForm" label="思考">
          <p class="mb-2 text-xs text-gray-500">默认关闭。打开后，该模型的请求会带 enable_thinking。</p>
          <Table
            :columns="[
              { title: '模型', dataIndex: 'model_name' },
              { title: '思考', dataIndex: 'thinking', width: 80 },
            ]"
            :data-source="modelRows"
            :pagination="false"
            row-key="model_name"
            size="small"
            :locale="{ emptyText: '先填写模型名' }"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.dataIndex === 'thinking'">
                <Switch :checked="record.thinking" @update:checked="(on: boolean) => setThinking(record.model_name, on)" />
              </template>
            </template>
          </Table>
        </Form.Item>
      </Form>
    </Modal>
  </Page>
</template>

<style scoped>
.bind-table :deep(.ant-table-thead > tr > th),
.bind-table :deep(.ant-table-tbody > tr > td) {
  padding-block: 12px;
}

.bind-form-bar {
  padding-top: 16px;
}

.bind-form {
  align-items: center;
  row-gap: 8px;
}

.bind-form :deep(.ant-form-item) {
  align-items: center;
  margin-bottom: 0;
}

.bind-form :deep(.ant-form-item-label),
.bind-form :deep(.ant-form-item-control-input) {
  display: flex;
  align-items: center;
}

.bind-form :deep(.ant-select-selector) {
  display: flex;
  align-items: center;
  min-height: var(--ant-control-height, 32px);
  padding-block: 4px;
}

.bind-form :deep(.ant-select-selection-item),
.bind-form :deep(.ant-select-selection-placeholder) {
  line-height: 1.375;
}
</style>
