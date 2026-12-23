<script lang="ts" setup>
import type {
  AppUser,
  InviteRelation,
  Membership,
  QuotaLot,
  RegistrationGift,
  YearlyQualification,
} from '#/api/tata';

import { ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Drawer, Image, Input, Modal, Popconfirm, Select, Space, Table, Tag, message } from 'ant-design-vue';
import dayjs from 'dayjs';

import {
  downloadAdminCSV,
  getUser,
  listInvites,
  listMemberships,
  listQuotaLots,
  listRegistrationGifts,
  listUsers,
  deleteUser,
  listYearlyQualifications,
  restoreUser,
} from '#/api/tata';

import { hasTataWrite } from '../access';
import { formatChinaTime } from '../format-china-time';

const canWrite = hasTataWrite('accounts');
const rows = ref<AppUser[]>([]);
const total = ref(0);
const page = ref(1);
const pageSize = ref(20);
const q = ref('');
const cancelled = ref<string | undefined>(undefined);
const merged = ref<string | undefined>(undefined);
const open = ref(false);
const loading = ref(false);
const current = ref<AppUser | null>(null);
const memberships = ref<Membership[]>([]);
const gifts = ref<RegistrationGift[]>([]);
const invites = ref<InviteRelation[]>([]);
const lots = ref<QuotaLot[]>([]);
const years = ref<YearlyQualification[]>([]);
const recentReadings = ref<Array<Record<string, unknown>>>([]);
const recentFollowups = ref<Array<Record<string, unknown>>>([]);
const recentOrders = ref<Array<Record<string, unknown>>>([]);
const quotaTotal = ref<number | null>(null);
const quotaUsed = ref<number | null>(null);
const quotaRemaining = ref<number | null>(null);
const range = ref<[dayjs.Dayjs, dayjs.Dayjs] | undefined>(undefined);

function formatTime(value: unknown) {
  return formatChinaTime(value);
}

function membershipLabel(row: AppUser) {
  if (row.membership_kind === 'year') return '年度会员';
  if (row.membership_kind === 'month') return '月度会员';
  if (row.membership_kind === 'trial') return '三天体验';
  if (row.is_member) return '会员';
  return '非会员';
}

function deviceLabel(row: AppUser) {
  const platform = String(row.register_platform || '').toLowerCase();
  const device = String(row.device_id || '').trim();
  const os = platform === 'ios' ? 'iOS' : platform === 'android' ? 'Android' : '';
  if (os && device) return `${os} · ${device}`;
  if (os) return os;
  if (device) return device;
  return '—';
}

function thirdPartyLabel(row: AppUser) {
  const parts: string[] = [];
  if (row.wechat_openid) parts.push('微信');
  if (row.apple_sub) parts.push('苹果');
  return parts.length ? parts.join('、') : '未绑定';
}

function registerTypeLabel(value: unknown) {
  if (value === 'email') return '邮箱';
  if (value === 'wechat') return '微信';
  if (value === 'apple') return '苹果';
  if (value === 'phone') return '手机';
  return '未知';
}

function quotaText(value: number | null) {
  return value == null ? '—' : String(value);
}

function canRestore(row: AppUser) {
  if (row.merged_into) return false;
  if (row.cancelled_at) return true;
  return !row.email && !row.wechat_openid && !row.apple_sub && !row.phone;
}

function confirmDelete(row: AppUser) {
  const name = row.nickname || row.name || `账号 ${row.id}`;
  Modal.confirm({
    title: `删除${name}？`,
    content:
      '会永久删除这个账号、并入它的账号，以及占卜、订单、会员和额度。原来的邮箱、微信、苹果可以重新注册。删除后不能恢复。',
    okText: '删除',
    okType: 'danger',
    cancelText: '取消',
    async onOk() {
      await deleteUser(row.id);
      message.success('已删除');
      if (current.value?.id === row.id) {
        open.value = false;
        current.value = null;
      }
      await load();
    },
  });
}

async function restore(row: AppUser) {
  const data = await restoreUser(row.id);
  message.success('已恢复，可以用原来的方式登录');
  Object.assign(row, {
    cancelled_at: null,
    email: data.email,
    wechat_openid: data.wechat_openid,
    apple_sub: data.apple_sub,
    phone: data.phone,
  });
  if (current.value?.id === row.id) {
    current.value = { ...current.value, ...row, cancelled_at: null };
  }
  await load();
}

function prefs(row: AppUser) {
  return row.explore_preferences ?? [];
}

function lotSource(source: string) {
  if (source === 'subscription') return '套餐赠送';
  if (source === 'pack') return '补充包';
  if (source === 'admin') return '人工补发';
  return source;
}

function skuKind(kind: string) {
  if (kind === 'year') return '年卡';
  if (kind === 'month') return '月卡';
  return kind || '—';
}

function membershipSource(platform: string) {
  if (platform === 'admin') return '后台开通';
  if (!platform) return '—';
  return platform;
}

function yearSource(source: string) {
  if (source === 'purchase') return '单买';
  if (source === 'year_subscription') return '年卡';
  if (source === 'membership') return '会员';
  return source || '未记录';
}

function queryParams() {
  const [from, to] = range.value ?? [];
  return {
    q: q.value.trim() || undefined,
    cancelled: cancelled.value,
    merged: merged.value,
    from: from?.format('YYYY-MM-DD'),
    to: to?.format('YYYY-MM-DD'),
    limit: pageSize.value,
    offset: (page.value - 1) * pageSize.value,
  };
}

async function load() {
  const data = await listUsers(queryParams());
  rows.value = data.items || [];
  total.value = data.total || 0;
}

async function exportCSV() {
  const sp = new URLSearchParams();
  const params = queryParams();
  Object.entries(params).forEach(([k, v]) => {
    if (v === undefined || v === null || v === '') return;
    if (k === 'limit' || k === 'offset') return;
    sp.set(k, String(v));
  });
  const qs = sp.toString();
  await downloadAdminCSV(`/users/export${qs ? `?${qs}&` : '?'}format=xlsx`, 'users.xlsx');
  message.success('已导出');
}

async function showEntitlements(row: AppUser) {
  current.value = row;
  open.value = true;
  loading.value = true;
  memberships.value = [];
  gifts.value = [];
  invites.value = [];
  lots.value = [];
  years.value = [];
  recentReadings.value = [];
  recentFollowups.value = [];
  recentOrders.value = [];
  quotaTotal.value = null;
  quotaUsed.value = null;
  quotaRemaining.value = null;
  try {
    const [member, gift, invite, lot, year, detail] = await Promise.all([
      listMemberships(row.id),
      listRegistrationGifts(row.id),
      listInvites(row.id),
      listQuotaLots(row.id),
      listYearlyQualifications(row.id),
      getUser(row.id),
    ]);
    memberships.value = member.items || [];
    gifts.value = gift.items || [];
    invites.value = invite.items || [];
    lots.value = lot.items || [];
    years.value = year.items || [];
    recentReadings.value = detail.recent_readings || [];
    recentFollowups.value = detail.recent_followups || [];
    recentOrders.value = detail.recent_orders || [];
    quotaTotal.value = detail.quota_total ?? null;
    quotaUsed.value = detail.quota_used ?? null;
    quotaRemaining.value = detail.quota_remaining ?? null;
  } finally {
    loading.value = false;
  }
}

load();
</script>

<template>
  <Page
    description="按关键词、注册日期、注销和合并状态筛选，可导出。详情里有占卜、追问、订单和权益。没有点击轨迹，也没有活动领奖记录。"
    title="全部用户"
  >
    <div class="mb-4 flex flex-wrap gap-2">
      <Input
        v-model:value="q"
        allow-clear
        placeholder="ID / 昵称 / 邮箱 / 手机"
        style="max-width: 260px"
        @press-enter="
          () => {
            page = 1;
            load();
          }
        "
      />
      <DatePicker.RangePicker v-model:value="range" />
      <Select
        v-model:value="cancelled"
        allow-clear
        placeholder="注销状态"
        style="width: 140px"
        :options="[
          { value: 'false', label: '正常' },
          { value: 'true', label: '已注销' },
        ]"
      />
      <Select
        v-model:value="merged"
        allow-clear
        placeholder="合并状态"
        style="width: 140px"
        :options="[
          { value: 'false', label: '未合并' },
          { value: 'true', label: '已合并' },
        ]"
      />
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
    <Table
      :columns="[
        { title: 'ID', dataIndex: 'id', width: 72 },
        { title: '头像', dataIndex: 'avatar_url', width: 72 },
        { title: '昵称', dataIndex: 'nickname', width: 120 },
        { title: '会员等级', dataIndex: 'membership_kind', width: 110 },
        { title: '注册时间', dataIndex: 'created_at', width: 180 },
        { title: '设备', dataIndex: 'device_id', width: 180 },
        { title: '第三方绑定', dataIndex: 'wechat_openid', width: 120 },
        { title: '邮箱绑定', dataIndex: 'email', width: 100 },
        { title: 'IP', dataIndex: 'register_ip', width: 140 },
        { title: 'UUID', dataIndex: 'public_id', width: 110 },
        { title: '会员到期时间', dataIndex: 'membership_expires_at', width: 180 },
        { title: '注册类型', dataIndex: 'register_type', width: 100 },
        { title: '注销状态', dataIndex: 'cancelled_at', width: 160 },
        { title: '最后登录时间', dataIndex: 'last_login_at', width: 180 },
        { title: '操作', dataIndex: 'action', width: 200, fixed: 'right' },
      ]"
      :data-source="rows"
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
      :scroll="{ x: 2100 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'avatar_url'">
          <Image v-if="record.avatar_url" :src="record.avatar_url" :width="40" :height="40" />
          <span v-else>—</span>
        </template>
        <template v-else-if="column.dataIndex === 'nickname'">
          {{ record.nickname || record.name || '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'membership_kind'">
          <Tag v-if="record.is_member" color="blue">{{ membershipLabel(record as AppUser) }}</Tag>
          <Tag v-else>非会员</Tag>
        </template>
        <template v-else-if="column.dataIndex === 'created_at'">
          {{ formatTime(record.created_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'device_id'">
          {{ deviceLabel(record as AppUser) }}
        </template>
        <template v-else-if="column.dataIndex === 'wechat_openid'">
          {{ thirdPartyLabel(record as AppUser) }}
        </template>
        <template v-else-if="column.dataIndex === 'email'">
          {{ record.email ? '已绑定' : '未绑定' }}
        </template>
        <template v-else-if="column.dataIndex === 'register_ip'">
          {{ record.register_ip || '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'public_id'">
          {{ record.public_id || '—' }}
        </template>
        <template v-else-if="column.dataIndex === 'membership_expires_at'">
          {{ formatTime(record.membership_expires_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'register_type'">
          {{ registerTypeLabel(record.register_type) }}
        </template>
        <template v-else-if="column.dataIndex === 'last_login_at'">
          {{ formatTime(record.last_login_at) }}
        </template>
        <template v-else-if="column.dataIndex === 'cancelled_at'">
          <Tag v-if="record.merged_into" color="orange">已合并 → {{ record.merged_into }}</Tag>
          <Tag v-else-if="record.cancelled_at" color="red">已注销</Tag>
          <Tag v-else color="green">正常</Tag>
        </template>
        <template v-else-if="column.dataIndex === 'action'">
          <Button type="link" @click="showEntitlements(record as AppUser)">详情</Button>
          <Popconfirm
            v-if="canWrite && canRestore(record as AppUser)"
            title="恢复这个账号？注销前的邮箱、微信或苹果会写回去，之后可以重新登录。"
            @confirm="restore(record as AppUser)"
          >
            <Button type="link">恢复</Button>
          </Popconfirm>
          <Button v-if="canWrite" danger type="link" @click="confirmDelete(record as AppUser)">删除</Button>
        </template>
      </template>
    </Table>
    <Drawer v-model:open="open" :title="`账号 ${current?.id ?? ''}`" width="820">
      <Space v-if="current && canWrite" class="mb-4">
        <Popconfirm
          v-if="canRestore(current)"
          title="恢复这个账号？注销前的邮箱、微信或苹果会写回去，之后可以重新登录。"
          @confirm="restore(current)"
        >
          <Button type="primary">恢复账号</Button>
        </Popconfirm>
        <Button danger @click="confirmDelete(current)">删除账号</Button>
      </Space>
      <h3 class="mb-2 font-medium">额度</h3>
      <div class="mb-4 grid grid-cols-3 gap-3">
        <div class="rounded border border-solid border-gray-200 p-3">
          <div class="text-sm opacity-70">总共额度</div>
          <div class="mt-1 text-xl font-medium">{{ quotaText(quotaTotal) }}</div>
        </div>
        <div class="rounded border border-solid border-gray-200 p-3">
          <div class="text-sm opacity-70">使用额度</div>
          <div class="mt-1 text-xl font-medium">{{ quotaText(quotaUsed) }}</div>
        </div>
        <div class="rounded border border-solid border-gray-200 p-3">
          <div class="text-sm opacity-70">剩余额度</div>
          <div class="mt-1 text-xl font-medium">{{ quotaText(quotaRemaining) }}</div>
        </div>
      </div>
      <h3 class="mb-2 font-medium">最近占卜</h3>
      <Table
        :columns="[
          { title: 'ID', dataIndex: 'id', width: 80 },
          { title: '类型', dataIndex: 'type', width: 90 },
          { title: '状态', dataIndex: 'stage_label', width: 120 },
          { title: '问题', dataIndex: 'question' },
        ]"
        :data-source="recentReadings"
        :loading="loading"
        :locale="{ emptyText: '没有占卜记录' }"
        :pagination="false"
        row-key="id"
        size="small"
      />
      <h3 class="mb-2 mt-4 font-medium">最近追问</h3>
      <Table
        :columns="[
          { title: '占卜', dataIndex: 'reading_id', width: 90 },
          { title: '内容', dataIndex: 'content' },
          { title: '时间', dataIndex: 'created_at', width: 180 },
        ]"
        :data-source="recentFollowups"
        :loading="loading"
        :locale="{ emptyText: '没有追问' }"
        :pagination="false"
        row-key="id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'created_at'">
            {{ formatTime(record.created_at) }}
          </template>
        </template>
      </Table>
      <h3 class="mb-2 mt-4 font-medium">最近订单</h3>
      <Table
        :columns="[
          { title: '订单', dataIndex: 'id', width: 80 },
          { title: '商品', dataIndex: 'sku_code' },
          { title: '验单', dataIndex: 'verify_status', width: 100 },
          { title: '金额(分)', dataIndex: 'price_amount_minor', width: 100 },
        ]"
        :data-source="recentOrders"
        :loading="loading"
        :locale="{ emptyText: '没有订单' }"
        :pagination="false"
        row-key="id"
        size="small"
      />
      <h3 class="mb-2 mt-4 font-medium">会员</h3>
      <Table
        :columns="[
          { title: '档位', dataIndex: 'sku_kind', width: 90 },
          { title: '状态', dataIndex: 'status', width: 90 },
          { title: '来源', dataIndex: 'platform', width: 110 },
          { title: '开始', dataIndex: 'starts_at' },
          { title: '到期', dataIndex: 'expires_at' },
          { title: '有效', dataIndex: 'active', width: 70 },
        ]"
        :data-source="memberships"
        :loading="loading"
        :locale="{ emptyText: '没有会员记录' }"
        :pagination="false"
        row-key="id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'sku_kind'">
            {{ skuKind(record.sku_kind) }}
          </template>
          <template v-else-if="column.dataIndex === 'platform'">
            {{ membershipSource(record.platform) }}
          </template>
          <template v-else-if="column.dataIndex === 'active'">
            {{ record.active ? '是' : '否' }}
          </template>
          <template v-else-if="column.dataIndex === 'starts_at'">
            {{ formatTime(record.starts_at) }}
          </template>
          <template v-else-if="column.dataIndex === 'expires_at'">
            {{ formatTime(record.expires_at) }}
          </template>
        </template>
      </Table>
      <h3 class="mb-2 mt-4 font-medium">注册赠送</h3>
      <Table
        :columns="[
          { title: '发放', dataIndex: 'granted_at' },
          { title: '可用', dataIndex: 'usable_at' },
          { title: '到期', dataIndex: 'expires_at' },
          { title: '剩余', dataIndex: 'remaining', width: 80 },
          { title: '使用', dataIndex: 'used_at' },
        ]"
        :data-source="gifts"
        :loading="loading"
        :locale="{ emptyText: '没有注册赠送' }"
        :pagination="false"
        row-key="user_id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'granted_at'">
            {{ formatTime(record.granted_at) }}
          </template>
          <template v-else-if="column.dataIndex === 'usable_at'">
            {{ formatTime(record.usable_at) }}
          </template>
          <template v-else-if="column.dataIndex === 'expires_at'">
            {{ formatTime(record.expires_at) }}
          </template>
          <template v-else-if="column.dataIndex === 'used_at'">
            {{ formatTime(record.used_at) }}
          </template>
        </template>
      </Table>
      <h3 class="mb-2 mt-4 font-medium">邀请</h3>
      <Table
        :columns="[
          { title: '邀请人', dataIndex: 'inviter_id', width: 90 },
          { title: '被邀请人', dataIndex: 'invitee_id', width: 100 },
          { title: '邀请人剩余', dataIndex: 'inviter_remaining', width: 110 },
          { title: '被邀请人剩余', dataIndex: 'invitee_remaining', width: 120 },
        ]"
        :data-source="invites"
        :loading="loading"
        :locale="{ emptyText: '没有邀请关系' }"
        :pagination="false"
        row-key="id"
        size="small"
      />
      <h3 class="mb-2 mt-4 font-medium">额度批次</h3>
      <Table
        :columns="[
          { title: '来源', dataIndex: 'source', width: 110 },
          { title: '剩余', dataIndex: 'remaining', width: 80 },
          { title: '总数', dataIndex: 'total', width: 80 },
          { title: '到期', dataIndex: 'expires_at' },
        ]"
        :data-source="lots"
        :loading="loading"
        :locale="{ emptyText: '没有额度批次' }"
        :pagination="false"
        row-key="id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'source'">
            {{ lotSource(record.source) }}
          </template>
          <template v-else-if="column.dataIndex === 'expires_at'">
            {{ formatTime(record.expires_at) }}
          </template>
        </template>
      </Table>
      <h3 class="mb-2 mt-4 font-medium">年运资格</h3>
      <Table
        :columns="[
          { title: '年份', dataIndex: 'year', width: 80 },
          { title: '已解锁', dataIndex: 'unlocked', width: 80 },
          { title: '使用状态', dataIndex: 'usage_status', width: 100 },
          { title: '来源', dataIndex: 'unlock_source', width: 90 },
          { title: '解锁时间', dataIndex: 'unlocked_at', width: 170 },
          { title: '报告状态', dataIndex: 'report_status', width: 100 },
          { title: '生成时间', dataIndex: 'generated_at', width: 170 },
        ]"
        :data-source="years"
        :loading="loading"
        :locale="{ emptyText: '没有年运资格' }"
        :pagination="false"
        row-key="year"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'unlocked'">
            {{ record.unlocked ? '是' : '否' }}
          </template>
          <template v-else-if="column.dataIndex === 'unlock_source'">
            {{ yearSource(record.unlock_source) }}
          </template>
          <template v-else-if="column.dataIndex === 'unlocked_at'">
            {{ formatTime(record.unlocked_at) }}
          </template>
          <template v-else-if="column.dataIndex === 'generated_at'">
            {{ formatTime(record.generated_at) }}
          </template>
        </template>
      </Table>
    </Drawer>
  </Page>
</template>
