<script lang="ts" setup>
import type { IAPOrder, IAPQuota, IAPSku } from '#/api/tata';

import { onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Image, Input, Select, Space, Table, message } from 'ant-design-vue';
import dayjs from 'dayjs';

import { downloadAdminCSV, getIAPQuota, listIAPOrders, listIAPSkus } from '#/api/tata';

import { formatChinaTime } from '../format-china-time';
import { useTataLookups } from '../use-tata-lookups';

const userId = ref('');
const verifyStatus = ref<string | undefined>(undefined);
const platform = ref<string | undefined>(undefined);
const skuCode = ref('');
const range = ref<[dayjs.Dayjs, dayjs.Dayjs] | undefined>(undefined);
const page = ref(1);
const pageSize = ref(20);
const total = ref(0);
const orders = ref<IAPOrder[]>([]);
const skus = ref<IAPSku[]>([]);
const quota = ref<IAPQuota | null>(null);
const ledger = ref<Array<Record<string, unknown>>>([]);

const { loadLookups, userLabel } = useTataLookups();
const filterUserLabel = ref('');

function queryParams() {
  const [from, to] = range.value ?? [];
  return {
    user_id: userId.value.trim() || undefined,
    verify_status: verifyStatus.value,
    platform: platform.value,
    sku_code: skuCode.value.trim() || undefined,
    from: from?.format('YYYY-MM-DD'),
    to: to?.format('YYYY-MM-DD'),
    limit: pageSize.value,
    offset: (page.value - 1) * pageSize.value,
  };
}

async function load() {
  await loadLookups();
  const data = await listIAPOrders(queryParams());
  orders.value = data.items || [];
  total.value = data.total || 0;
  const id = userId.value.trim();
  if (id) {
    quota.value = await getIAPQuota(id);
    ledger.value = quota.value.ledger || [];
    filterUserLabel.value = userLabel(Number(id));
  } else {
    quota.value = null;
    ledger.value = [];
    filterUserLabel.value = '';
  }
}

async function exportCSV() {
  const sp = new URLSearchParams();
  const params = queryParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v === undefined || v === null || v === '' || k === 'limit' || k === 'offset') return;
    sp.set(k, String(v));
  });
  const qs = sp.toString();
  await downloadAdminCSV(`/iap/orders/export${qs ? `?${qs}&` : '?'}format=xlsx`, 'iap_orders.xlsx');
  message.success('已导出');
}

function priceText(row: IAPOrder) {
  if (row.price_amount_minor == null) return '—';
  const yuan = (row.price_amount_minor / 100).toFixed(2);
  return row.price_estimated ? `${yuan}（估）` : yuan;
}

function formatTime(value: unknown) {
  return formatChinaTime(value);
}

function skuPlanLabel(row: IAPOrder) {
  const name = String(row.sku_name || '').trim();
  if (name) return name;
  if (row.sku_kind === 'month_subscription') return '会员 · 月卡';
  if (row.sku_kind === 'year_subscription') return '会员 · 年卡';
  if (row.sku_kind === 'quota_pack') return '额度补充包';
  if (row.sku_kind === 'yearly_unlock') return '年运解锁';
  if (row.sku_kind === 'deck_year') return '牌组 · 年度畅享';
  if (row.sku_kind === 'deck_bundle') return '牌组 · 打包';
  if (row.sku_kind === 'deck_single') return '牌组 · 单套';
  if (row.sku_kind === 'deck_addon') return '牌组 · 后续加购';
  return row.sku_code || row.sku_kind || '—';
}

function channelLabel(value: unknown) {
  if (value === 'apple_iap') return 'Apple IAP';
  if (value === 'alipay') return '支付宝';
  if (value === 'play') return 'Google Play';
  return value ? String(value) : '—';
}

function orderStatusLabel(value: unknown) {
  if (value === 'pending') return '待支付';
  if (value === 'paid') return '已支付';
  if (value === 'failed') return '失败';
  if (value === 'refunded') return '已退款';
  return value ? String(value) : '—';
}

onMounted(async () => {
  skus.value = await listIAPSkus();
  await load();
});
</script>

<template>
  <Page
    description="按用户/验单/平台/SKU 筛选分页导出。渠道含 apple_iap / alipay / play；兑换码不在此列表。金额优先订单快照，否则按当前 SKU 价估算。"
    title="支付订单"
  >
    <div class="mb-4 flex flex-wrap gap-2">
      <Input v-model:value="userId" placeholder="用户 ID" style="max-width: 160px" @press-enter="load" />
      <Select
        v-model:value="verifyStatus"
        allow-clear
        placeholder="验单状态"
        style="width: 140px"
        :options="[
          { value: 'pending', label: 'pending' },
          { value: 'verified', label: 'verified' },
          { value: 'failed', label: 'failed' },
        ]"
      />
      <Select
        v-model:value="platform"
        allow-clear
        placeholder="平台"
        style="width: 140px"
        :options="[
          { value: 'app_store', label: 'App Store' },
          { value: 'play', label: 'Play' },
        ]"
      />
      <Input v-model:value="skuCode" placeholder="SKU code" style="max-width: 160px" />
      <DatePicker.RangePicker v-model:value="range" />
      <Space>
        <Button
          type="primary"
          @click="
            () => {
              page = 1;
              load();
            }
          "
        >
          查询
        </Button>
        <Button @click="exportCSV">导出 Excel</Button>
      </Space>
    </div>
    <p v-if="quota" class="mb-4">
      {{ filterUserLabel }} · 额度 {{ quota.quota_remaining ?? quota.balance ?? 0 }}
    </p>
    <Table
      :columns="[
        { title: '创建时间', dataIndex: 'created_at', width: 180 },
        { title: '会员方案', dataIndex: 'sku_name', width: 160 },
        { title: '支付渠道', dataIndex: 'channel', width: 120 },
        { title: '头像', dataIndex: 'avatar_url', width: 72 },
        { title: '昵称', dataIndex: 'nickname', width: 140 },
        { title: '订单状态', dataIndex: 'status', width: 100 },
        { title: '支付时间', dataIndex: 'paid_at', width: 180 },
        { title: '支付金额', dataIndex: 'price_amount_minor', width: 120 },
        { title: 'UUID', dataIndex: 'order_uuid', width: 220 },
      ]"
      :scroll="{ x: 1300 }"
      :data-source="orders"
      row-key="id"
      :pagination="{
        current: page,
        pageSize,
        total,
        showSizeChanger: true,
        onChange: (p: number, ps: number) => {
          page = p;
          pageSize = ps;
          load();
        },
      }"
      :locale="{ emptyText: '暂无订单' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'created_at'">
          {{ formatTime(record.created_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'sku_name'">
          {{ skuPlanLabel(record as IAPOrder) }}
        </template>
        <template v-else-if="column.dataIndex === 'channel'">
          {{ channelLabel(record.channel) }}
        </template>
        <template v-else-if="column.dataIndex === 'avatar_url'">
          <Image v-if="record.avatar_url" :src="record.avatar_url" :width="40" :height="40" />
          <span v-else>—</span>
        </template>
        <template v-else-if="column.dataIndex === 'nickname'">
          {{ record.nickname || record.name || userLabel(record.user_id) }}
        </template>
        <template v-else-if="column.dataIndex === 'status'">
          {{ orderStatusLabel(record.status) }}
        </template>
        <template v-else-if="column.dataIndex === 'paid_at'">
          {{ formatTime(record.paid_at || record.verified_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'price_amount_minor'">
          {{ priceText(record as IAPOrder) }}
        </template>
        <template v-else-if="column.dataIndex === 'order_uuid'">
          {{ record.order_uuid || '—' }}
        </template>
      </template>
    </Table>
    <Table
      v-if="ledger.length"
      class="mt-4"
      :columns="[
        { title: '分账', dataIndex: 'bucket' },
        { title: '变动', dataIndex: 'delta' },
        { title: '余额', dataIndex: 'balance_after' },
        { title: '原因', dataIndex: 'reason' },
        { title: '交易号', dataIndex: 'store_transaction_id' },
      ]"
      :data-source="ledger"
      row-key="id"
      :pagination="{ pageSize: 20 }"
    />
    <Table
      class="mt-4"
      :columns="[
        { title: '商品位', dataIndex: 'display_name' },
        { title: '类型', dataIndex: 'kind' },
        { title: 'App Store', dataIndex: 'app_store_product_id' },
        { title: 'Play', dataIndex: 'play_product_id' },
        { title: '价格', dataIndex: 'price_amount_minor' },
        { title: '开通赠送额度', dataIndex: 'quota_grant' },
      ]"
      :data-source="skus"
      row-key="id"
      :pagination="false"
      :locale="{ emptyText: '暂无 SKU 配置' }"
    />
  </Page>
</template>
