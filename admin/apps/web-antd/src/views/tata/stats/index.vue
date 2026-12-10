<script lang="ts" setup>
import { ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, DatePicker } from 'ant-design-vue';
import dayjs from 'dayjs';

import { downloadAdminCSV } from '#/api/tata/export';

import PayOverview from '../pay-overview/index.vue';
import UserStats from '../user-stats/index.vue';

const range = ref<[dayjs.Dayjs, dayjs.Dayjs]>([dayjs().subtract(29, 'day'), dayjs()]);

function query() {
  const [from, to] = range.value;
  return { from: from.format('YYYY-MM-DD'), to: to.format('YYYY-MM-DD') };
}

async function exportSheet() {
  const { from, to } = query();
  await downloadAdminCSV(`/users/stats/export?from=${from}&to=${to}&format=xlsx`, 'user_stats.xlsx');
}
</script>

<template>
  <Page description="注册、画像和付费从自己的库里算。日活、留存、渠道包、入口点击和弹窗曝光看友盟。日期含开始和结束当天，按上海时间。" title="统计">
    <div class="mb-4 rounded border border-gray-700/40 p-4 text-sm leading-6">
      <div class="mb-2 font-medium">统计说明</div>
      <ul class="list-disc space-y-1 pl-5 text-gray-500">
        <li>用户人数是全部未注销账号，不随日期变化。性别、年龄、探索偏好、注册地区也是这批人。</li>
        <li>日新增是所选日期里新注册、且没有被合并掉的账号。</li>
        <li>日活、留存、渠道包、入口点击和弹窗曝光看友盟。</li>
        <li>付费只算验单成功的订单。付费人数是期内至少付过一次的人，付费率是付费人数除以同期新增。</li>
      </ul>
    </div>
    <div class="mb-4 flex flex-wrap items-center gap-3">
      <DatePicker.RangePicker v-model:value="range" />
      <Button @click="exportSheet">导出 Excel</Button>
    </div>
    <UserStats embedded :from="query().from" :to="query().to" />
    <PayOverview embedded :from="query().from" :to="query().to" />
  </Page>
</template>
