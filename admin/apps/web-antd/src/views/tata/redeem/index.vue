<script lang="ts" setup>
import type { IAPSku, RedeemCode } from '#/api/tata';

import { computed, onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Radio,
  Select,
  Switch,
  Table,
  message,
} from 'ant-design-vue';

import {
  createRedeemCodes,
  getCopy,
  listIAPSkus,
  listRedeemCodes,
  updateRedeemCode,
} from '#/api/tata';

import { hasTataWrite } from '../access';
import { formatChinaTime } from '../format-china-time';

const redeemSkuKinds = new Set([
  'month_subscription',
  'year_subscription',
  'quota_pack',
  'yearly_unlock',
  'deck_year',
  'deck_bundle',
  'deck_single',
  'deck_addon',
]);

const kindLabel: Record<string, string> = {
  quota: '裸额度',
  free_count: '历史权益',
  month_subscription: '会员 · 月卡',
  year_subscription: '会员 · 年卡',
  quota_pack: '额度补充包',
  yearly_unlock: '年运解锁',
  deck_year: '牌组 · 年度畅享',
  deck_bundle: '牌组 · 打包',
  deck_single: '牌组 · 单套',
  deck_addon: '牌组 · 后续加购',
  trial_3d: '三天体验',
};

const rows = ref<RedeemCode[]>([]);
const skus = ref<IAPSku[]>([]);
const deckOptions = ref<{ label: string; value: string }[]>([]);
const deckNames = ref<Record<string, string>>({});
const note = ref('');
const open = ref(false);
const editing = ref<RedeemCode | null>(null);
const form = ref(emptyForm());
const canWrite = computed(() => hasTataWrite('pay'));
const trialPreview = ref<{ available: boolean; month_quota: number | null; amount: number | null }>({
  available: false,
  month_quota: null,
  amount: null,
});

const groupLabel: Record<string, string> = {
  month_subscription: '会员',
  year_subscription: '会员',
  quota_pack: '额度包',
  yearly_unlock: '年运',
  deck_year: '牌组',
  deck_bundle: '牌组',
  deck_single: '牌组',
  deck_addon: '牌组',
};

const skuOptions = computed(() => {
  const buckets = new Map<string, { label: string; value: string }[]>();
  const groupOrder = ['会员', '额度包', '年运', '牌组'];
  for (const sku of skus.value) {
    if (!sku.enabled || !redeemSkuKinds.has(sku.kind)) continue;
    const group = groupLabel[sku.kind] || sku.kind;
    const pool = sku.actual_quota ?? sku.quota_grant;
    const grant =
      sku.kind === 'quota_pack' && pool != null ? ` · ${pool} 额度` : '';
    const list = buckets.get(group) || [];
    list.push({
      label: `${sku.display_name || sku.code}（${sku.code}${grant}）`,
      value: sku.code,
    });
    buckets.set(group, list);
  }
  return groupOrder
    .filter((label) => (buckets.get(label) || []).length > 0)
    .map((label) => ({ label, options: buckets.get(label)! }));
});

const selectedSku = computed(() =>
  skus.value.find((s) => s.code === form.value.sku_code),
);

const needAddonDeck = computed(
  () => !editing.value && form.value.mode === 'sku' && selectedSku.value?.kind === 'deck_addon',
);

const boundDeckKind = computed(() => {
  const kind = selectedSku.value?.kind;
  return kind === 'deck_single' || kind === 'deck_bundle' || kind === 'deck_year';
});

function deckLabel(code: string) {
  return deckNames.value[code] ? `${deckNames.value[code]}（${code}）` : code;
}

const boundDeckText = computed(() => {
  if (editing.value || form.value.mode !== 'sku' || !boundDeckKind.value) return '';
  const codes = selectedSku.value?.deck_codes || [];
  const names = codes.map(deckLabel);
  if (selectedSku.value?.covers_future) {
    names.push('以后新增的需解锁牌组');
  }
  return names.join('、');
});

function emptyForm() {
  return {
    mode: 'sku' as 'sku' | 'quota' | 'trial',
    sku_code: undefined as string | undefined,
    addon_deck_code: undefined as string | undefined,
    kind: 'quota',
    amount: null as number | null,
    benefit_name: '',
    code: '',
    count: 1,
    max_redemptions: 1 as number | null,
    expires_at: '',
    enabled: true,
  };
}

function kindText(kind: string) {
  return kindLabel[kind] || kind || '—';
}

function quotaText(row: RedeemCode) {
  if (row.amount && row.amount > 0) return String(row.amount);
  if (row.kind === 'month_subscription' || row.kind === 'year_subscription') {
    const sku = skus.value.find((item) => item.code === row.sku_code);
    const pool = sku?.actual_quota ?? sku?.quota_grant;
    if (pool && pool > 0) return String(pool);
  }
  return '—';
}

async function load() {
  const data = await listRedeemCodes();
  rows.value = data.items || [];
  note.value = data.permission_note || '';
  trialPreview.value = data.trial_preview || { available: false, month_quota: null, amount: null };
}

async function loadCatalog() {
  const [skuList, decks] = await Promise.all([
    listIAPSkus(),
    getCopy('decks').catch(() => ({ items: [] as unknown[] })),
  ]);
  skus.value = skuList || [];
  const names: Record<string, string> = {};
  const options: { label: string; value: string }[] = [];
  for (const deck of (decks.items as { code?: string; name?: string; unlock_required?: boolean; enabled?: boolean }[]) || []) {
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
  open.value = true;
}

function showEdit(row: RedeemCode) {
  editing.value = row;
  form.value = {
    mode: row.kind === 'trial_3d' ? 'trial' : row.sku_code ? 'sku' : 'quota',
    sku_code: row.sku_code || undefined,
    addon_deck_code: row.addon_deck_code || undefined,
    kind: String(row.kind || 'quota'),
    amount: row.amount,
    benefit_name: String(row.benefit_name || ''),
    code: String(row.code || ''),
    count: 1,
    max_redemptions: row.max_redemptions,
    expires_at: String(row.expires_at || ''),
    enabled: row.enabled !== false,
  };
  open.value = true;
}

async function copyCode(code: string) {
  await navigator.clipboard.writeText(code);
  message.success('已复制');
}

async function save() {
  if (editing.value) {
    await updateRedeemCode(Number(editing.value.id), {
      enabled: form.value.enabled,
      benefit_name: form.value.benefit_name,
      max_redemptions: form.value.max_redemptions ?? 0,
      expires_at: form.value.expires_at.trim(),
    });
    message.success('已保存');
  } else {
    const body: Parameters<typeof createRedeemCodes>[0] = {
      count: form.value.count || 1,
      enabled: form.value.enabled,
    };
    if (form.value.mode === 'sku') {
      if (!form.value.sku_code) {
        message.error('请选择商品');
        return;
      }
      body.sku_code = form.value.sku_code;
      const kind = selectedSku.value?.kind;
      if (kind === 'deck_single' || kind === 'deck_bundle') {
        if (!selectedSku.value?.deck_codes?.length) {
          message.error('这个商品还没有绑定牌组，请先到价位里选择');
          return;
        }
      }
      if (needAddonDeck.value) {
        const addon = form.value.addon_deck_code?.trim();
        if (!addon) {
          message.error('请选择要解锁的牌组');
          return;
        }
        body.addon_deck_code = addon;
      }
      const benefit = form.value.benefit_name.trim();
      if (benefit) {
        body.benefit_name = benefit;
      }
    } else if (form.value.mode === 'trial') {
      if (!trialPreview.value.available) {
        message.error('月卡额度不足，无法生成三天体验码');
        return;
      }
      body.kind = 'trial_3d';
      const benefit = form.value.benefit_name.trim();
      if (benefit) {
        body.benefit_name = benefit;
      }
    } else {
      if (!form.value.amount || form.value.amount <= 0) {
        message.error('请填写额度数量');
        return;
      }
      if (!form.value.benefit_name.trim()) {
        message.error('请填写权益名称');
        return;
      }
      body.kind = 'quota';
      body.amount = form.value.amount;
      body.benefit_name = form.value.benefit_name.trim();
    }
    const custom = form.value.code.trim();
    if (custom) {
      body.code = custom;
    }
    if (form.value.max_redemptions) {
      body.max_redemptions = form.value.max_redemptions;
    }
    const expires = form.value.expires_at.trim();
    if (expires) {
      body.expires_at = expires;
    }
    const created = await createRedeemCodes(body);
    const codes = (created.items || []).map((item) => item.code).join('、');
    message.success(codes ? `已生成：${codes}` : '已生成');
  }
  open.value = false;
  await load();
}

onMounted(async () => {
  await Promise.all([load(), loadCatalog()]);
});
</script>

<template>
  <Page
    description="优先选商品生成兑换码，核销和付费发同样的权益。单套和打包按价位里绑定的牌组发放；后续加购再选一套需要解锁的牌组。也可发运营裸额度。空码则自动生成 XXXX-XXXX。"
    title="兑换码"
  >
    <template #extra>
      <Button v-if="canWrite" type="primary" @click="showCreate">生成兑换码</Button>
    </template>
    <p v-if="note" class="mb-4 text-sm opacity-70">{{ note }}</p>
    <Table
      :columns="[
        { title: '兑换码', dataIndex: 'code' },
        { title: '类型', dataIndex: 'kind', width: 140 },
        { title: 'SKU', dataIndex: 'sku_code', width: 140 },
        { title: '额度', dataIndex: 'amount', width: 80 },
        { title: '权益名', dataIndex: 'benefit_name' },
        { title: '已核销 / 上限', dataIndex: 'usage', width: 140 },
        { title: '过期', dataIndex: 'expires_at' },
        { title: '启用', dataIndex: 'enabled', width: 80 },
        { title: '创建时间', dataIndex: 'created_at' },
        { title: '操作', dataIndex: 'action', width: 140 },
      ]"
      :data-source="rows"
      row-key="id"
      :pagination="{ pageSize: 20 }"
      :locale="{ emptyText: '暂无兑换码' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'kind'">
          {{ kindText(String(record.kind || '')) }}
        </template>
        <template v-else-if="column.dataIndex === 'amount'">
          {{ quotaText(record as RedeemCode) }}
        </template>
        <template v-else-if="column.dataIndex === 'sku_code'">
          <span v-if="record.sku_code">
            {{ record.sku_code }}
            <template v-if="record.addon_deck_code">
              · {{ deckLabel(String(record.addon_deck_code)) }}
            </template>
          </span>
          <span v-else>—</span>
        </template>
        <template v-else-if="column.dataIndex === 'usage'">
          {{ record.redeemed_count }}
          /
          {{ record.max_redemptions == null ? '不限' : record.max_redemptions }}
        </template>
        <template v-else-if="column.dataIndex === 'expires_at'">
          {{ formatChinaTime(record.expires_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'created_at'">
          {{ formatChinaTime(record.created_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'enabled'">
          {{ record.enabled ? '是' : '否' }}
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button type="link" @click="copyCode(String(record.code))">复制</Button>
          <Button v-if="canWrite" type="link" @click="showEdit(record as RedeemCode)">编辑</Button>
        </template>
      </template>
    </Table>
    <Modal
      v-model:open="open"
      :title="editing ? '编辑兑换码' : '生成兑换码'"
      @ok="save"
    >
      <Form layout="vertical">
        <template v-if="!editing">
          <Form.Item label="发放方式">
            <Radio.Group v-model:value="form.mode">
              <Radio.Button value="sku">IAP 商品</Radio.Button>
              <Radio.Button value="quota">裸额度</Radio.Button>
              <Radio.Button value="trial">三天体验</Radio.Button>
            </Radio.Group>
          </Form.Item>
          <Form.Item v-if="form.mode === 'trial'" label="到账">
            <Input
              :value="
                trialPreview.available
                  ? `当前月卡额度 ${trialPreview.month_quota}，本码到账 ${trialPreview.amount}`
                  : '月卡额度不足，无法生成三天体验码'
              "
              disabled
            />
          </Form.Item>
          <Form.Item v-if="form.mode === 'sku'" label="商品（sku_code）" required>
            <Select
              v-model:value="form.sku_code"
              allow-clear
              show-search
              option-filter-prop="label"
              placeholder="月/年卡、额度包、年运、牌组"
              :options="skuOptions"
              style="width: 100%"
            />
          </Form.Item>
          <Form.Item v-if="boundDeckKind" label="包含的牌组">
            <Input :value="boundDeckText || '还没有绑定牌组'" disabled />
          </Form.Item>
          <Form.Item v-if="needAddonDeck" label="要解锁的牌组" required>
            <Select
              v-model:value="form.addon_deck_code"
              allow-clear
              show-search
              option-filter-prop="label"
              placeholder="选择需要解锁的牌组"
              :options="deckOptions"
              style="width: 100%"
            />
          </Form.Item>
          <Form.Item v-if="form.mode === 'quota'" label="额度数量" required>
            <InputNumber
              v-model:value="form.amount"
              :min="1"
              style="width: 100%"
            />
          </Form.Item>
        </template>
        <template v-else>
          <Form.Item label="类型">
            <Input :value="kindText(form.kind)" disabled />
          </Form.Item>
          <Form.Item v-if="form.sku_code" label="SKU">
            <Input :value="form.sku_code" disabled />
          </Form.Item>
          <Form.Item v-if="form.addon_deck_code" label="要解锁的牌组">
            <Input :value="deckLabel(form.addon_deck_code)" disabled />
          </Form.Item>
          <Form.Item v-if="!form.sku_code" label="额度">
            <InputNumber v-model:value="form.amount" disabled style="width: 100%" />
          </Form.Item>
        </template>
        <Form.Item
          :label="
            form.mode === 'quota' && !editing
              ? '权益名称（必填）'
              : form.mode === 'trial'
                ? '权益名称（可空，默认三天体验）'
                : '权益名称（可空，SKU 默认用商品名）'
          "
          :required="form.mode === 'quota' && !editing"
        >
          <Input v-model:value="form.benefit_name" placeholder="例如 新春礼" />
        </Form.Item>
        <Form.Item v-if="!editing" label="自定义码（可空，空则自动生成）">
          <Input v-model:value="form.code" placeholder="仅 count=1 时可填" />
        </Form.Item>
        <Form.Item v-if="!editing" label="生成个数">
          <InputNumber v-model:value="form.count" :min="1" :max="100" style="width: 100%" />
        </Form.Item>
        <Form.Item label="核销上限（空或 0 表示不限）">
          <InputNumber v-model:value="form.max_redemptions" :min="0" style="width: 100%" />
        </Form.Item>
        <Form.Item label="过期时间 RFC3339（可空）">
          <Input v-model:value="form.expires_at" placeholder="2026-12-31T16:00:00Z" />
        </Form.Item>
        <Form.Item label="启用">
          <Switch v-model:checked="form.enabled" />
        </Form.Item>
      </Form>
    </Modal>
  </Page>
</template>
