<script lang="ts" setup>
import { Page } from '@vben/common-ui';

import PayOverview from '../pay-overview/index.vue';
import UserStats from '../user-stats/index.vue';
</script>

<template>
  <Page description="用户与付费。登录后默认打开这一页。" title="统计">
    <UserStats embedded />
    <PayOverview embedded />
  </Page>
</template>
