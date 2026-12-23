<script lang="ts" setup>
import type { UploadFile } from 'ant-design-vue';

import { computed, ref } from 'vue';

import { useVbenModal } from '@vben/common-ui';

import { Image, Table, Upload, message } from 'ant-design-vue';

import { useVbenForm } from '#/adapter/form';
import { fileListFromURL, fileListToURL, imageUploadProps } from '#/api/core/upload';
import { listCards, updateCopy } from '#/api/tata';

const emit = defineEmits(['success']);

type FaceRow = {
  card_id: number;
  card_name: string;
  image_url?: null | string;
};

type StyleFormData = null | Record<string, unknown>;

const formData = ref<StyleFormData>(null);
const faceRows = ref<FaceRow[]>([]);
const faceUploads = ref<Record<number, UploadFile[]>>({});
const getTitle = computed(() => (formData.value?.code ? '编辑牌组' : '添加牌组'));

function applyFaceRows(faces: FaceRow[]) {
  faceRows.value = faces;
  const uploads: Record<number, UploadFile[]> = {};
  for (const row of faces) {
    uploads[row.card_id] = fileListFromURL(
      typeof row.image_url === 'string' ? row.image_url : '',
    );
  }
  faceUploads.value = uploads;
}

function normalizeTags(raw: unknown): string[] {
  const list = Array.isArray(raw) ? raw : [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const item of list) {
    const tag = String(item ?? '').trim();
    if (!tag || seen.has(tag)) {
      continue;
    }
    seen.add(tag);
    out.push(tag);
  }
  return out;
}

async function loadBlankFaces() {
  const data = await listCards();
  applyFaceRows(
    (data.items || []).map((card) => ({
      card_id: Number(card.card_id ?? card.id),
      card_name: String(card.card_name || card.name || `牌 ${card.id}`),
      image_url: '',
    })),
  );
}

const [Form, formApi] = useVbenForm({
  layout: 'vertical',
  schema: [
    {
      component: 'Input',
      fieldName: 'code',
      label: '编码',
      rules: 'required',
    },
    {
      component: 'Input',
      fieldName: 'name',
      label: '名称',
      rules: 'required',
    },
    {
      component: 'Textarea',
      componentProps: {
        maxlength: 200,
        placeholder: '一句介绍，最多 200 字',
        rows: 3,
        showCount: true,
      },
      fieldName: 'description',
      // 字数统计外层默认按内容收缩，拉满后和编码、名称同一行宽。
      formItemClass: '[&_.ant-input-textarea]:w-full [&_textarea]:w-full',
      label: '描述',
    },
    {
      component: 'Select',
      componentProps: {
        mode: 'tags',
        open: false,
        placeholder: '输入后回车添加，最多 8 个，每个最多 16 字',
        tokenSeparators: [',', '，'],
      },
      defaultValue: [],
      fieldName: 'tags',
      formItemClass: '[&_.ant-select]:w-full',
      label: '标签',
    },
    {
      component: 'Upload',
      componentProps: imageUploadProps('decks'),
      fieldName: 'back_url',
      label: '卡背',
      renderComponentContent: () => {
        return {
          default: () => '上传卡背',
        };
      },
    },
    {
      component: 'Switch',
      componentProps: {
        checkedChildren: '需解锁',
        unCheckedChildren: '免费',
      },
      defaultValue: false,
      fieldName: 'unlock_required',
      help: '打开后，未购买且没有年卡权益的用户不能选用这套牌。',
      label: '需要解锁',
    },
    {
      component: 'Switch',
      defaultValue: true,
      fieldName: 'enabled',
      label: '启用',
    },
  ],
  showDefaultActions: false,
});

function setFaceUpload(cardId: number, list: UploadFile[]) {
  faceUploads.value = { ...faceUploads.value, [cardId]: list.slice(-1) };
}

function buildFacesPayload() {
  return faceRows.value.map((row) => ({
    card_id: row.card_id,
    image_url: fileListToURL(faceUploads.value[row.card_id]),
  }));
}

const [Modal, modalApi] = useVbenModal<StyleFormData>({
  class: 'w-[840px]',
  async onConfirm() {
    const { valid } = await formApi.validate();
    if (!valid) {
      return;
    }
    const data = await formApi.getValues();
    const tags = normalizeTags(data.tags);
    if (tags.length > 8) {
      message.error('标签过多');
      return;
    }
    if (tags.some((tag) => [...tag].length > 16)) {
      message.error('标签过长');
      return;
    }
    modalApi.lock();
    try {
      // 封面上传已下线：不传 cover_url，保留库内原 thumbnail；卡背照常保存。
      await updateCopy('decks', {
        code: data.code,
        name: data.name,
        description: String(data.description ?? '').trim(),
        tags,
        back_url: fileListToURL(data.back_url),
        enabled: data.enabled,
        unlock_required: !!data.unlock_required,
        sort_order: formData.value?.sort_order,
        faces: buildFacesPayload(),
      });
      message.success('已保存');
      modalApi.close();
      emit('success');
    } finally {
      modalApi.lock(false);
    }
  },
  async onOpenChange(isOpen) {
    if (!isOpen) {
      return;
    }
    const data = modalApi.getData();
    if (data?.code) {
      formData.value = data;
      applyFaceRows(
        ((data.faces as FaceRow[]) || []).map((row) => ({
          card_id: Number(row.card_id),
          card_name: String(row.card_name || `牌 ${row.card_id}`),
          image_url: row.image_url || '',
        })),
      );
      formApi.setValues({
        code: data.code,
        name: data.name,
        description: typeof data.description === 'string' ? data.description : '',
        tags: normalizeTags(data.tags),
        enabled: data.enabled ?? true,
        unlock_required: !!data.unlock_required,
        back_url: fileListFromURL(
          typeof data.back_url === 'string' ? data.back_url : '',
        ),
      });
      return;
    }
    formData.value = null;
    formApi.reset();
    try {
      await loadBlankFaces();
    } catch {
      faceRows.value = [];
      faceUploads.value = {};
    }
  },
});

defineExpose({ modalApi });
</script>

<template>
  <Modal :title="getTitle">
    <Form class="mx-4" />
    <div class="mx-4 mb-4">
      <div class="mb-2 text-sm font-medium">卡面（本套 78 张；文案在「牌目录」，售价在「价位」）</div>
      <Table
        :columns="[
          { title: '序号', dataIndex: 'card_id', width: 72 },
          { title: '牌名', dataIndex: 'card_name', width: 120 },
          { title: '预览', dataIndex: 'preview', width: 72 },
          { title: '图片', dataIndex: 'upload' },
        ]"
        :data-source="faceRows"
        :locale="{ emptyText: '正在加载 78 张牌…' }"
        :pagination="false"
        :scroll="{ y: 320 }"
        row-key="card_id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.dataIndex === 'preview'">
            <Image
              v-if="fileListToURL(faceUploads[record.card_id])"
              :src="fileListToURL(faceUploads[record.card_id])"
              :width="40"
            />
            <span v-else>—</span>
          </template>
          <template v-else-if="column.dataIndex === 'upload'">
            <Upload
              v-bind="imageUploadProps('decks')"
              :file-list="faceUploads[record.card_id] || []"
              @update:file-list="(list) => setFaceUpload(record.card_id, list as UploadFile[])"
            >
              上传
            </Upload>
          </template>
        </template>
      </Table>
    </div>
  </Modal>
</template>
