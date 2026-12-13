<script lang="ts" setup>
import { ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker, Select } from 'ant-design-vue';
import dayjs from 'dayjs';

import { downloadAdminCSV } from '#/api/tata/export';

import PayOverview from '../pay-overview/index.vue';
import UserStats from '../user-stats/index.vue';

const range = ref<[dayjs.Dayjs, dayjs.Dayjs]>([dayjs().subtract(29, 'day'), dayjs()]);
const grain = ref<'day' | 'week' | 'month'>('day');

function query() {
  const [from, to] = range.value;
  return { from: from.format('YYYY-MM-DD'), to: to.format('YYYY-MM-DD'), grain: grain.value };
}

async function exportSheet() {
  const { from, to } = query();
  await downloadAdminCSV(
    `/users/stats/export?from=${from}&to=${to}&grain=${grain.value}&format=xlsx`,
    'user_stats.xlsx',
  );
}
</script>

<template>
  <Page description="注册、画像和付费从自己的库里算。新增可以按日、周、月看，并分开记 iOS、Android。日活、留存、渠道包、入口点击和弹窗曝光看友盟。日期含开始和结束当天，按上海时间。" title="统计">
    <div class="mb-4 rounded border border-gray-700/40 p-4 text-sm leading-6">
      <div class="mb-2 font-medium">统计说明</div>
      <ul class="list-disc space-y-1 pl-5 text-gray-500">
        <li>用户人数是全部未注销账号，不随日期变化。性别、年龄、探索偏好、注册地区也是这批人。</li>
        <li>新增是所选日期里新注册、且没有被合并掉的账号。按周从周一开始，不满一整周或整月时只算所选日期里的人。</li>
        <li>iOS、Android 是注册成功时记下的端。客户端没传端，或这列恢复之前的老账号，都算未知。这不是友盟的激活数。</li>
        <li>日活、留存、渠道包、入口点击和弹窗曝光看友盟。</li>
        <li>付费只算验单成功的订单。付费人数是期内至少付过一次的人，付费率是付费人数除以同期新增。</li>
      </ul>
    </div>
    <div class="mb-4 flex flex-wrap items-center gap-3">
      <DatePicker.RangePicker v-model:value="range" />
      <Select
        v-model:value="grain"
        style="width: 120px"
        :options="[
          { value: 'day', label: '按日' },
          { value: 'week', label: '按周' },
          { value: 'month', label: '按月' },
        ]"
      />
      <Button @click="exportSheet">导出 Excel</Button>
    </div>
    <UserStats embedded :from="query().from" :grain="query().grain" :to="query().to" />
    <PayOverview embedded :from="query().from" :to="query().to" />
  </Page>
</template>
