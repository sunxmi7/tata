<script lang="ts" setup>
import type { EchartsUIType } from '@vben/plugins/echarts';
import type { UserStatGroup } from '#/api/tata';

import { onMounted, ref, watch } from 'vue';

import { Page } from '@vben/common-ui';
import { EchartsUI, useEcharts } from '@vben/plugins/echarts';

import { Card } from 'ant-design-vue';

import { getUserStats } from '#/api/tata';

const props = defineProps<{ embedded?: boolean; from?: string; to?: string }>();

const total = ref(0);
const updatedAt = ref('');
const notes = ref<string[]>([]);
const genderRef = ref<EchartsUIType>();
const ageRef = ref<EchartsUIType>();
const exploreRef = ref<EchartsUIType>();
const regionRef = ref<EchartsUIType>();
const dailyRef = ref<EchartsUIType>();
const activeRef = ref<EchartsUIType>();
const retainRef = ref<EchartsUIType>();
const platformRef = ref<EchartsUIType>();
const channelRef = ref<EchartsUIType>();
const { renderEcharts: renderGender } = useEcharts(genderRef);
const { renderEcharts: renderAge } = useEcharts(ageRef);
const { renderEcharts: renderExplore } = useEcharts(exploreRef);
const { renderEcharts: renderRegion } = useEcharts(regionRef);
const { renderEcharts: renderDaily } = useEcharts(dailyRef);
const { renderEcharts: renderActive } = useEcharts(activeRef);
const { renderEcharts: renderRetain } = useEcharts(retainRef);
const { renderEcharts: renderPlatform } = useEcharts(platformRef);
const { renderEcharts: renderChannel } = useEcharts(channelRef);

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
    title: { left: 'center', text: title, textStyle: { fontSize: 14 } },
    tooltip: {
      formatter: '{b}<br/>人数/次数：{c}',
      trigger: 'item' as const,
    },
  };
}

async function load() {
  const stats = await getUserStats(props.from && props.to ? { from: props.from, to: props.to } : { days: 30 });
  total.value = stats.total_users ?? 0;
  updatedAt.value = stats.updated_at || '';
  notes.value = stats.notes || [];
  const active = stats.daily_active || [];
  const retention = stats.retention || [];
  await Promise.all([
    renderGender(pieOption('性别', stats.gender)),
    renderAge(pieOption('年龄', stats.age)),
    renderExplore(pieOption('探索偏好', stats.explore)),
    renderRegion(pieOption('注册地区', stats.region)),
    renderPlatform(pieOption('新增端', stats.platform_new)),
    renderChannel(pieOption('注册渠道', stats.channel_new)),
    renderActive({
      grid: { left: 40, right: 20, top: 40, bottom: 40 },
      series: [{ data: active.map((d) => d.count), name: '日活', type: 'line' as const, smooth: true }],
      title: { left: 'center', text: '日活', textStyle: { fontSize: 14 } },
      tooltip: { trigger: 'axis' as const },
      xAxis: { data: active.map((d) => d.date.slice(5)), type: 'category' as const },
      yAxis: { minInterval: 1, type: 'value' as const },
    }),
    renderRetain({
      grid: { left: 40, right: 20, top: 40, bottom: 40 },
      series: [{ data: retention.map((d) => d.rate), name: '次日留存%', type: 'line' as const, smooth: true }],
      title: { left: 'center', text: '次日留存率', textStyle: { fontSize: 14 } },
      tooltip: { trigger: 'axis' as const },
      xAxis: { data: retention.map((d) => d.date.slice(5)), type: 'category' as const },
      yAxis: { max: 100, type: 'value' as const },
    }),
    renderDaily({
      grid: { left: 40, right: 20, top: 40, bottom: 40 },
      series: [
        {
          data: (stats.daily_new || []).map((d) => d.count),
          name: '日新增',
          type: 'line' as const,
          smooth: true,
        },
      ],
      title: { left: 'center', text: '近 30 日新增', textStyle: { fontSize: 14 } },
      tooltip: { trigger: 'axis' as const },
      xAxis: {
        data: (stats.daily_new || []).map((d) => d.date.slice(5)),
        type: 'category' as const,
      },
      yAxis: { minInterval: 1, type: 'value' as const },
    }),
  ]);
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
            description: '日新增、日活、次日留存、分端、渠道和画像。数据更新时间见下方口径。',
            title: `用户概览（${total} 人）`,
          }
    "
  >
    <div v-if="embedded" class="mb-3 text-base font-medium">用户概览（{{ total }} 人）</div>
    <p v-if="embedded" class="mb-4 text-sm text-gray-500">
      日新增、日活、次日留存、分端和渠道。更新时间 {{ updatedAt || '—' }}
    </p>
    <div class="mb-4 grid grid-cols-1 gap-4 xl:grid-cols-2">
      <Card title="日新增">
        <EchartsUI ref="dailyRef" height="280px" />
      </Card>
      <Card title="日活">
        <EchartsUI ref="activeRef" height="280px" />
      </Card>
      <Card title="次日留存">
        <EchartsUI ref="retainRef" height="280px" />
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
      <Card title="新增端">
        <EchartsUI ref="platformRef" height="320px" />
      </Card>
      <Card title="注册渠道">
        <EchartsUI ref="channelRef" height="320px" />
      </Card>
    </div>
    <p v-if="notes.length" class="mt-4 text-sm text-gray-500">
      口径：{{ notes.join('；') }}
    </p>
  </component>
</template>
