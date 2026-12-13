<script lang="ts" setup>
import type { EchartsUIType } from '@vben/plugins/echarts';
import type { UserDailyNew, UserStatGroup, UserStatItem } from '#/api/tata';

import { computed, defineComponent, h, onMounted, ref, watch } from 'vue';

import { Page } from '@vben/common-ui';
import { EchartsUI, useEcharts } from '@vben/plugins/echarts';

import { Card } from 'ant-design-vue';
import dayjs from 'dayjs';

import { getUserStats } from '#/api/tata';

const props = defineProps<{ embedded?: boolean; from?: string; grain?: 'day' | 'week' | 'month'; to?: string }>();

const trendTitle = computed(() => {
  if (props.grain === 'week') return '周新增';
  if (props.grain === 'month') return '月新增';
  return '日新增';
});

const total = ref(0);
const platform = ref({ ios: 0, android: 0, unknown: 0 });
const updatedAt = ref('');
const genderRef = ref<EchartsUIType>();
const ageRef = ref<EchartsUIType>();
const exploreRef = ref<EchartsUIType>();
const regionRef = ref<EchartsUIType>();
const dailyRef = ref<EchartsUIType>();
const genderItems = ref<UserStatItem[]>([]);
const ageItems = ref<UserStatItem[]>([]);
const exploreItems = ref<UserStatItem[]>([]);
const regionItems = ref<UserStatItem[]>([]);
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
  if (props.grain === 'month') return date.slice(0, 7);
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

const PieLegend = defineComponent({
  props: {
    items: { type: Array as () => UserStatItem[], required: true },
  },
  setup(props) {
    return () =>
      h(
        'div',
        { class: 'flex flex-wrap justify-center gap-x-4 gap-y-2 px-3 pb-3 text-sm leading-5 text-gray-400' },
        props.items.map((item, index) =>
          h('span', { class: 'inline-flex items-center gap-1.5', key: item.label }, [
            h('i', {
              class: 'inline-block h-2.5 w-2.5 shrink-0 rounded-sm',
              style: { background: colors[index % colors.length] },
            }),
            `${item.label} ${item.percent}%`,
          ]),
        ),
      );
  },
});

function filledItems(group: UserStatGroup | undefined) {
  return (group?.items ?? []).filter((item) => item.count > 0);
}

function pieOption(title: string, items: UserStatItem[]) {
  return {
    series: [
      {
        avoidLabelOverlap: true,
        center: ['50%', '50%'],
        color: colors,
        data: items.map((item) => ({ name: item.label, value: item.count })),
        itemStyle: { borderColor: '#fff', borderRadius: 8, borderWidth: 2 },
        label: {
          formatter: '{b} {d}%',
          show: true,
        },
        labelLayout: { hideOverlap: true },
        labelLine: { length: 12, length2: 10 },
        minShowLabelAngle: 20,
        name: title,
        radius: ['34%', '56%'],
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
  const stats = await getUserStats(
    props.from && props.to
      ? { from: props.from, grain: props.grain, to: props.to }
      : { days: 30, grain: props.grain },
  );
  total.value = stats.total_users ?? 0;
  platform.value = {
    ios: stats.platform_new?.ios ?? 0,
    android: stats.platform_new?.android ?? 0,
    unknown: stats.platform_new?.unknown ?? 0,
  };
  updatedAt.value = stats.updated_at ? clock(stats.updated_at) : '';
  genderItems.value = filledItems(stats.gender);
  ageItems.value = filledItems(stats.age);
  exploreItems.value = filledItems(stats.explore);
  regionItems.value = filledItems(stats.region);
  const daily = stats.daily_new || [];
  await Promise.all([
    renderGender(pieOption('性别', genderItems.value)),
    renderAge(pieOption('年龄', ageItems.value)),
    renderExplore(pieOption('探索偏好', exploreItems.value)),
    renderRegion(pieOption('注册地区', regionItems.value)),
    renderDaily(lineOption(trendTitle.value, datesOf(daily), daily.map((row) => row.count))),
  ]);
}

function datesOf(rows: UserDailyNew[]) {
  return rows.map((row) => row.date);
}

onMounted(load);
watch(() => [props.from, props.to, props.grain], load);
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
      这个人数不随上面的日期变化。折线按所选日期和周期。更新于 {{ updatedAt || '—' }}
    </p>
    <div class="mb-4">
      <Card :title="trendTitle">
        <template #extra>
          <div class="flex items-center gap-2 text-sm">
            <span class="rounded-md bg-gray-500/10 px-2.5 py-1">iOS {{ platform.ios }}</span>
            <span class="rounded-md bg-gray-500/10 px-2.5 py-1">Android {{ platform.android }}</span>
            <span class="rounded-md bg-gray-500/10 px-2.5 py-1">未知 {{ platform.unknown }}</span>
          </div>
        </template>
        <EchartsUI ref="dailyRef" height="280px" />
      </Card>
    </div>
    <div class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <Card title="性别占比">
        <EchartsUI ref="genderRef" height="280px" />
        <PieLegend :items="genderItems" />
      </Card>
      <Card title="年龄占比">
        <EchartsUI ref="ageRef" height="280px" />
        <PieLegend :items="ageItems" />
      </Card>
      <Card title="探索类型占比">
        <EchartsUI ref="exploreRef" height="280px" />
        <PieLegend :items="exploreItems" />
      </Card>
      <Card title="注册地区">
        <EchartsUI ref="regionRef" height="280px" />
        <PieLegend :items="regionItems" />
      </Card>
    </div>
  </component>
</template>
