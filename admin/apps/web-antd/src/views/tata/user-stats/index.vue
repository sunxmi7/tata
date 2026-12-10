<script lang="ts" setup>
import type { EchartsUIType } from '@vben/plugins/echarts';
import type { UserDailyNew, UserStatGroup } from '#/api/tata';

import { onMounted, ref, watch } from 'vue';

import { Page } from '@vben/common-ui';
import { EchartsUI, useEcharts } from '@vben/plugins/echarts';

import { Card } from 'ant-design-vue';
import dayjs from 'dayjs';

import { getUserStats } from '#/api/tata';

const props = defineProps<{ embedded?: boolean; from?: string; to?: string }>();

const total = ref(0);
const updatedAt = ref('');
const genderRef = ref<EchartsUIType>();
const ageRef = ref<EchartsUIType>();
const exploreRef = ref<EchartsUIType>();
const regionRef = ref<EchartsUIType>();
const dailyRef = ref<EchartsUIType>();
const { renderEcharts: renderGender } = useEcharts(genderRef);
const { renderEcharts: renderAge } = useEcharts(ageRef);
const { renderEcharts: renderExplore } = useEcharts(exploreRef);
const { renderEcharts: renderRegion } = useEcharts(regionRef);
const { renderEcharts: renderDaily } = useEcharts(dailyRef);

const colors = [
  '#5ab1ef',
  '#b6a2de',
  '#67e0e3',
  '#2ec7c9',
  '#ffb980',
  '#d87a80',
  '#8d98b3',
  '#97b552',
  '#95706d',
  '#dc69aa',
];

function clock(value: string) {
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed.format('YYYY-MM-DD HH:mm') : value;
}

function dayLabel(date: string) {
  return date.slice(5);
}

function lineOption(name: string, dates: string[], values: Array<null | number>) {
  return {
    grid: { bottom: 28, left: 40, right: 16, top: 16 },
    series: [
      {
        connectNulls: false,
        data: values,
        name,
        showSymbol: true,
        smooth: false,
        symbolSize: 6,
        type: 'line' as const,
      },
    ],
    tooltip: { trigger: 'axis' as const },
    xAxis: {
      axisLabel: { hideOverlap: true },
      data: dates.map(dayLabel),
      type: 'category' as const,
    },
    yAxis: { min: 0, minInterval: 1, type: 'value' as const },
  };
}

function pieOption(title: string, group: UserStatGroup | undefined) {
  const items = group?.items ?? [];
  return {
    legend: {
      bottom: 0,
      left: 'center',
      type: 'scroll' as const,
    },
    series: [
      {
        avoidLabelOverlap: true,
        color: colors,
        data: items.map((item) => ({ name: `${item.label} ${item.percent}%`, value: item.count })),
        emphasis: {
          label: { fontWeight: 'bold' as const, show: true },
        },
        itemStyle: { borderColor: '#fff', borderRadius: 8, borderWidth: 2 },
        label: { formatter: '{b}\n{c}', show: true },
        name: title,
        radius: ['36%', '62%'],
        type: 'pie' as const,
      },
    ],
    tooltip: {
      formatter: '{b}<br/>人数/次数：{c}',
      trigger: 'item' as const,
    },
  };
}

async function load() {
  const stats = await getUserStats(props.from && props.to ? { from: props.from, to: props.to } : { days: 30 });
  total.value = stats.total_users ?? 0;
  updatedAt.value = stats.updated_at ? clock(stats.updated_at) : '';
  const daily = stats.daily_new || [];
  await Promise.all([
    renderGender(pieOption('性别', stats.gender)),
    renderAge(pieOption('年龄', stats.age)),
    renderExplore(pieOption('探索偏好', stats.explore)),
    renderRegion(pieOption('注册地区', stats.region)),
    renderDaily(lineOption('日新增', datesOf(daily), daily.map((row) => row.count))),
  ]);
}

function datesOf(rows: UserDailyNew[]) {
  return rows.map((row) => row.date);
}

onMounted(load);
watch(() => [props.from, props.to], load);
</script>

<template>
  <component
    :is="embedded ? 'div' : Page"
    v-bind="
      embedded
        ? {}
        : {
            description: '日新增和画像。日活、留存、渠道包看友盟。',
            title: `用户概览（${total} 人）`,
          }
    "
  >
    <div v-if="embedded" class="mb-1 text-base font-medium">用户（全部未注销 {{ total }} 人）</div>
    <p v-if="embedded" class="mb-4 text-sm text-gray-500">
      这个人数不随上面的日期变化。折线才按所选日期。更新于 {{ updatedAt || '—' }}
    </p>
    <div class="mb-4">
      <Card title="日新增">
        <EchartsUI ref="dailyRef" height="280px" />
      </Card>
    </div>
    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <Card title="性别占比">
        <EchartsUI ref="genderRef" height="320px" />
      </Card>
      <Card title="年龄占比">
        <EchartsUI ref="ageRef" height="320px" />
      </Card>
      <Card title="探索类型占比">
        <EchartsUI ref="exploreRef" height="320px" />
      </Card>
      <Card title="注册地区">
        <EchartsUI ref="regionRef" height="320px" />
      </Card>
    </div>
  </component>
</template>
