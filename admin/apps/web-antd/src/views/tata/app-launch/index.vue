<script lang="ts" setup>
import type { AppLaunch } from '#/api/tata';

import { computed, onMounted, ref } from 'vue';

import { Page } from '@vben/common-ui';

import { Button, Form, Switch, message } from 'ant-design-vue';

import { getAppLaunch, updateAppLaunch } from '#/api/tata';

import { hasTataWrite } from '../access';

const canWrite = computed(() => hasTataWrite('content'));
const loading = ref(false);
const saving = ref(false);
const launched = ref(false);

function apply(data: AppLaunch) {
  launched.value = data.launched;
}

async function load() {
  loading.value = true;
  try {
    apply(await getAppLaunch());
  } finally {
    loading.value = false;
  }
}

async function save() {
  saving.value = true;
  try {
    apply(await updateAppLaunch({ launched: launched.value }));
    message.success('已保存');
  } finally {
    saving.value = false;
  }
}

onMounted(load);
</script>

<template>
  <Page title="App 上线">
    <Form layout="vertical" style="max-width: 560px">
      <Form.Item label="App 是否已经上线">
        <Switch
          v-model:checked="launched"
          :disabled="!canWrite || loading"
          checked-children="已上线"
          un-checked-children="未上线"
        />
      </Form.Item>
      <Button v-if="canWrite" type="primary" :loading="saving" @click="save">保存</Button>
    </Form>
  </Page>
</template>
