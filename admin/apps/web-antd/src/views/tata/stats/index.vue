<script lang="ts" setup>
import type { EntryStat } from '#/api/tata';

import { onMounted, ref, watch } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Table } from 'ant-design-vue';
import dayjs from 'dayjs';

import { getAnalytics } from '#/api/tata';
import { downloadAdminCSV } from '#/api/tata/export';

import PayOverview from '../pay-overview/index.vue';
import UserStats from '../user-stats/index.vue';

const range = ref<[dayjs.Dayjs, dayjs.Dayjs]>([dayjs().subtract(29, 'day'), dayjs()]);
const entries = ref<EntryStat[]>([]);
const updatedAt = ref('');
const notes = ref<string[]>([]);

function query() {
  const [from, to] = range.value;
  return { from: from.format('YYYY-MM-DD'), to: to.format('YYYY-MM-DD') };
}

async function loadEntries() {
  const data = await getAnalytics(query());
  entries.value = data.ranking || data.entries || [];
  updatedAt.value = data.updated_at || '';
  notes.value = data.notes || [];
}

async function exportSheet() {
  const { from, to } = query();
  await downloadAdminCSV(`/users/stats/export?from=${from}&to=${to}&format=xlsx`, 'user_stats.xlsx');
  await downloadAdminCSV(`/analytics/export?from=${from}&to=${to}&format=xlsx`, 'entries.xlsx');
}

onMounted(loadEntries);
watch(range, loadEntries);
</script>

<template>
  <Page description="用户、入口点击和付费。登录后默认打开这一页。" title="统计">
    <div class="mb-4 flex flex-wrap items-center gap-3">
      <DatePicker.RangePicker v-model:value="range" />
      <Button @click="exportSheet">导出 Excel</Button>
      <span v-if="updatedAt" class="text-sm text-gray-500">点击数据更新于 {{ updatedAt }}</span>
    </div>
    <UserStats embedded :from="query().from" :to="query().to" />
    <div class="mt-8 mb-3 text-base font-medium">入口点击与跳出</div>
    <Table
      :columns="[
        { title: '入口', dataIndex: 'label' },
        { title: '曝光次数', dataIndex: 'views', width: 100 },
        { title: '点击次数', dataIndex: 'clicks', width: 100 },
        { title: '点击率', dataIndex: 'click_rate', width: 90 },
        { title: '跳出率', dataIndex: 'bounce_rate', width: 90 },
      ]"
      :data-source="entries"
      :pagination="false"
      row-key="label"
      :locale="{ emptyText: '还没有入口上报' }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.dataIndex === 'click_rate' || column.dataIndex === 'bounce_rate'">
          {{ record[column.dataIndex] }}%
        </template>
      </template>
    </Table>
    <p v-if="notes.length" class="mt-3 text-sm text-gray-500">口径：{{ notes.join('；') }}</p>
    <PayOverview embedded :from="query().from" :to="query().to" />
  </Page>
</template>
