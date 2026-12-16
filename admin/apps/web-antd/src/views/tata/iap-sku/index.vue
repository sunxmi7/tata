<script lang="ts" setup>
import type { IAPSku } from '#/api/tata';

import { computed, onMounted, ref } from 'vue';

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
  message,
} from 'ant-design-vue';

import { createIAPSku, getCopy, listIAPSkus, updateIAPSku } from '#/api/tata';

import { hasTataWrite } from '../access';

const kindOptions = [
  {
    label: '会员',
    options: [
      { label: '月卡', value: 'month_subscription' },
      { label: '年卡', value: 'year_subscription' },
    ],
  },
  {
    label: '额度',
    options: [{ label: '额度补充包', value: 'quota_pack' }],
  },
  {
    label: '年运',
    options: [{ label: '年运解锁', value: 'yearly_unlock' }],
  },
  {
    label: '牌组',
    options: [
      { label: '年度畅享', value: 'deck_year' },
      { label: '打包', value: 'deck_bundle' },
      { label: '单套', value: 'deck_single' },
      { label: '后续加购', value: 'deck_addon' },
    ],
  },
];

const kindLabel: Record<string, string> = {
  month_subscription: '会员 · 月卡',
  year_subscription: '会员 · 年卡',
  quota_pack: '额度补充包',
  yearly_unlock: '年运解锁',
  deck_year: '牌组 · 年度畅享',
  deck_bundle: '牌组 · 打包',
  deck_single: '牌组 · 单套',
  deck_addon: '牌组 · 后续加购',
};

const quotaKinds = new Set(['month_subscription', 'year_subscription', 'quota_pack']);

const deckKinds = new Set(['deck_year', 'deck_bundle', 'deck_single', 'deck_addon']);

const rows = ref<IAPSku[]>([]);
const deckOptions = ref<{ label: string; value: string }[]>([]);
const deckNames = ref<Record<string, string>>({});
const filterKind = ref<string | undefined>();
const open = ref(false);
const editing = ref<IAPSku | null>(null);
const form = ref(emptyForm());

const canWrite = computed(() => hasTataWrite('pay'));

function emptyForm() {
  return {
    code: '',
    kind: 'month_subscription',
    display_name: '',
    price_amount_minor: null as number | null,
    price_currency: 'CNY',
    quota_grant: null as number | null,
    actual_quota: null as number | null,
    period_count: null as number | null,
    app_store_product_id: '',
    play_product_id: '',
    copy: '',
    deck_codes: [] as string[],
    covers_future: false,
    is_recommended: false,
    enabled: true,
  };
}

const bindsDecks = computed(
  () => form.value.kind === 'deck_single' || form.value.kind === 'deck_bundle' || form.value.kind === 'deck_year',
);

async function load() {
  rows.value = await listIAPSkus(filterKind.value);
}

async function loadDecks() {
  const data = await getCopy('decks').catch(() => ({ items: [] as unknown[] }));
  const items = (data.items as { code?: string; name?: string; unlock_required?: boolean; enabled?: boolean }[]) || [];
  const names: Record<string, string> = {};
  const options: { label: string; value: string }[] = [];
  for (const deck of items) {
    if (!deck.code) continue;
    names[deck.code] = deck.name || deck.code;
    if (deck.unlock_required && deck.enabled !== false) {
      options.push({
        label: `${deck.name || deck.code}（${deck.code}）`,
        value: deck.code,
      });
    }
  }
  deckNames.value = names;
  deckOptions.value = options;
}

function showCreate() {
  editing.value = null;
  form.value = emptyForm();
  if (filterKind.value) {
    form.value.kind = filterKind.value;
  }
  open.value = true;
}

function showEdit(row: IAPSku) {
  editing.value = row;
  form.value = {
    code: String(row.code ?? ''),
    kind: String(row.kind ?? 'month_subscription'),
    display_name: String(row.display_name ?? ''),
    price_amount_minor: (row.price_amount_minor as number | null) ?? null,
    price_currency: String(row.price_currency ?? 'CNY'),
    quota_grant: (row.quota_grant as number | null) ?? null,
    actual_quota: (row.actual_quota as number | null) ?? null,
    period_count: (row.period_count as number | null) ?? null,
    app_store_product_id: String(row.app_store_product_id ?? ''),
    play_product_id: String(row.play_product_id ?? ''),
    copy: String(row.copy ?? ''),
    deck_codes: [...(row.deck_codes || [])],
    covers_future: row.covers_future === true,
    is_recommended: row.is_recommended === true,
    enabled: row.enabled !== false,
  };
  open.value = true;
}

function priceText(minor: unknown) {
  if (typeof minor !== 'number') {
    return '—';
  }
  return `¥${(minor / 100).toFixed(2)}（${minor} 分）`;
}

function onDeckCodes(value: string | string[]) {
  if (form.value.kind === 'deck_single') {
    const code = Array.isArray(value) ? value[value.length - 1] : value;
    form.value.deck_codes = code ? [code] : [];
    return;
  }
  form.value.deck_codes = Array.isArray(value) ? value : value ? [value] : [];
}

function deckLabel(code: string) {
  return deckNames.value[code] ? `${deckNames.value[code]}（${code}）` : code;
}

function noteText(row: IAPSku) {
  const codes = row.deck_codes?.length ? row.deck_codes.map(deckLabel).join('、') : '';
  const future = row.covers_future ? '含以后需解锁的牌组' : '';
  return [row.note, codes, future].filter(Boolean).join(' ');
}

function payload() {
  const body: Record<string, unknown> = {
    display_name: form.value.display_name,
    app_store_product_id: form.value.app_store_product_id,
    play_product_id: form.value.play_product_id,
    price_currency: form.value.price_currency,
    copy: form.value.copy,
    is_recommended: form.value.is_recommended,
    enabled: form.value.enabled,
  };
  if (!editing.value) {
    body.code = form.value.code;
    body.kind = form.value.kind;
  }
  if (form.value.price_amount_minor != null) {
    body.price_amount_minor = form.value.price_amount_minor;
  }
  if (quotaKinds.has(form.value.kind)) {
    if (form.value.quota_grant != null) {
      body.quota_grant = form.value.quota_grant;
    }
    if (form.value.actual_quota != null) {
      body.actual_quota = form.value.actual_quota;
    }
  }
  if (form.value.period_count != null) {
    body.period_count = form.value.period_count;
  }
  if (deckKinds.has(form.value.kind)) {
    body.deck_codes = bindsDecks.value ? form.value.deck_codes : [];
    body.covers_future = form.value.kind === 'deck_year' && form.value.covers_future;
  }
  return body;
}

async function save() {
  if (form.value.kind === 'deck_single' && form.value.deck_codes.length !== 1) {
    message.error('单套请选择一套需要解锁的牌组');
    return;
  }
  if (form.value.kind === 'deck_bundle' && form.value.deck_codes.length === 0) {
    message.error('打包请选择需要解锁的牌组');
    return;
  }
  if (editing.value) {
    await updateIAPSku(Number(editing.value.id), payload());
  } else {
    await createIAPSku(payload());
  }
  message.success('已保存');
  open.value = false;
  await load();
}

onMounted(async () => {
  await Promise.all([load(), loadDecks()]);
});
</script>

<template>
  <Page
    description="全部商品售价都在这里：会员、额度补充包、年运、牌组商品。价格单位是分。牌组商品只绑定「需要解锁」的牌组，名单跟「内容 → 牌组」一致。卡背和卡面仍在牌组页维护。"
    title="价位"
  >
    <template #extra>
      <div class="flex gap-2">
        <Select
          v-model:value="filterKind"
          allow-clear
          placeholder="全部类型"
          style="width: 160px"
          :options="kindOptions"
          @change="load"
        />
        <Button v-if="canWrite" type="primary" @click="showCreate">新建</Button>
      </div>
    </template>
    <Table
      :columns="[
        { title: '编码', dataIndex: 'code' },
        { title: '类型', dataIndex: 'kind' },
        { title: '名称', dataIndex: 'display_name' },
        { title: '价格', dataIndex: 'price_amount_minor' },
        { title: '大约解读次数', dataIndex: 'quota_grant' },
        { title: '实际额度', dataIndex: 'actual_quota' },
        { title: '推荐', dataIndex: 'is_recommended' },
        { title: '说明', dataIndex: 'note', ellipsis: true },
        { title: 'App Store 商品号', dataIndex: 'app_store_product_id' },
        { title: '启用', dataIndex: 'enabled' },
        { title: '操作', dataIndex: 'action' },
      ]"
      :data-source="rows"
      row-key="id"
      :pagination="false"
      :locale="{ emptyText: '暂无价位' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'kind'">
          {{ kindLabel[String(record.kind)] || record.kind }}
        </template>
        <template v-else-if="column.dataIndex === 'price_amount_minor'">
          {{ priceText(record.price_amount_minor) }}
        </template>
        <template v-else-if="column.dataIndex === 'quota_grant'">
          {{ record.quota_grant ?? '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'actual_quota'">
          {{ record.actual_quota ?? '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'is_recommended'">
          {{ record.is_recommended ? '是' : '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'note'">
          {{ noteText(record as IAPSku) }}
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button v-if="canWrite" type="link" @click="showEdit(record as IAPSku)">编辑</Button>
        </template>
      </template>
    </Table>
    <Modal v-model:open="open" :title="editing ? '编辑价位' : '新建价位'" @ok="save">
      <Form layout="vertical">
        <Form.Item label="编码">
          <Input v-model:value="form.code" :disabled="!!editing" placeholder="例如 pack_quota_20" />
        </Form.Item>
        <Form.Item label="类型">
          <Select v-model:value="form.kind" :disabled="!!editing" :options="kindOptions" />
        </Form.Item>
        <Form.Item label="名称">
          <Input v-model:value="form.display_name" />
        </Form.Item>
        <Form.Item label="价格（分）">
          <InputNumber v-model:value="form.price_amount_minor" :min="1" style="width: 100%" />
        </Form.Item>
        <Form.Item label="货币">
          <Select
            v-model:value="form.price_currency"
            :options="[
              { label: 'CNY', value: 'CNY' },
              { label: 'USD', value: 'USD' },
            ]"
          />
        </Form.Item>
        <Form.Item v-if="quotaKinds.has(form.kind)" label="大约解读次数">
          <InputNumber v-model:value="form.quota_grant" :min="1" placeholder="App 展示，未配置留空" style="width: 100%" />
        </Form.Item>
        <Form.Item v-if="quotaKinds.has(form.kind)" label="实际额度">
          <InputNumber v-model:value="form.actual_quota" :min="1" placeholder="入账并扣使用量，未配置则按大约解读次数入账" style="width: 100%" />
        </Form.Item>
        <Form.Item v-if="form.kind === 'month_subscription' || form.kind === 'year_subscription'" label="周期数量">
          <InputNumber v-model:value="form.period_count" :min="1" style="width: 100%" />
        </Form.Item>
        <Form.Item v-if="bindsDecks" label="包含的牌组" required>
          <Select
            :value="form.kind === 'deck_single' ? form.deck_codes[0] : form.deck_codes"
            allow-clear
            show-search
            option-filter-prop="label"
            :mode="form.kind === 'deck_single' ? undefined : 'multiple'"
            placeholder="选择需要解锁的牌组"
            :options="deckOptions"
            style="width: 100%"
            @change="onDeckCodes"
          />
        </Form.Item>
        <Form.Item v-else-if="form.kind === 'deck_addon'" label="包含的牌组">
          <Input value="兑换时再指定一套需要解锁的牌组" disabled />
        </Form.Item>
        <Form.Item v-if="form.kind === 'deck_year'" label="含以后新增的需解锁牌组">
          <Switch v-model:checked="form.covers_future" />
        </Form.Item>
        <Form.Item label="App Store 商品号">
          <Input v-model:value="form.app_store_product_id" />
        </Form.Item>
        <Form.Item label="Play 商品号">
          <Input v-model:value="form.play_product_id" />
        </Form.Item>
        <Form.Item
          :label="form.kind === 'year_subscription' ? '专属活动权益文案' : '展示文案'"
        >
          <Input.TextArea v-model:value="form.copy" :rows="3" placeholder="空表示未定稿" />
        </Form.Item>
        <Form.Item
          v-if="form.kind === 'month_subscription' || form.kind === 'year_subscription'"
          label="推荐角标"
        >
          <Switch v-model:checked="form.is_recommended" />
        </Form.Item>
        <Form.Item label="启用">
          <Switch v-model:checked="form.enabled" />
        </Form.Item>
      </Form>
    </Modal>
  </Page>
</template>
