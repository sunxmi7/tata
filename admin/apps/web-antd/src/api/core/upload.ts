import type { UploadFile } from 'ant-design-vue';

import { apiOrigin, requestClient } from '#/api/request';

const loopbackHost = /^(localhost|127\.0\.0\.1|\[::1\]|::1)$/i;

/** 上传接口若按反代的本机 Host 返回 127.0.0.1，改成当前接口的公网域名，浏览器才打得开。 */
export function reachableAssetURL(raw?: null | string) {
  const value = raw?.trim() || '';
  if (!value) {
    return '';
  }
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    return value;
  }
  if (!loopbackHost.test(parsed.hostname)) {
    return value;
  }
  const origin = apiOrigin();
  if (!origin) {
    return value;
  }
  return `${origin}${parsed.pathname}${parsed.search}`;
}

interface UploadFileParams {
  file: File;
  folder?: string;
  onError?: (error: Error) => void;
  onProgress?: (progress: { percent: number }) => void;
  onSuccess?: (data: any, file: File) => void;
}

export async function upload_file({
  file,
  folder,
  onError,
  onProgress,
  onSuccess,
}: UploadFileParams) {
  try {
    onProgress?.({ percent: 0 });

    const query = folder ? `?folder=${encodeURIComponent(folder)}` : '';
    const data = await requestClient.upload(`/uploads${query}`, { file });
    const url = reachableAssetURL(typeof data?.url === 'string' ? data.url : '');
    const body = url && data && typeof data === 'object' ? { ...data, url } : data;
    // 卡片缩略图只认 file.url / thumbUrl，不认 response.url。写到 File 上，组件成功回调会原样带过去。
    if (url) {
      Object.assign(file, { thumbUrl: url, url });
    }

    onProgress?.({ percent: 100 });
    onSuccess?.(body, file);
  } catch (error) {
    onError?.(error instanceof Error ? error : new Error(String(error)));
  }
}

export function imageUploadProps(folder: string) {
  return {
    accept: '.png,.jpg,.jpeg,.webp,.gif',
    customRequest: (params: UploadFileParams) => upload_file({ ...params, folder }),
    listType: 'picture-card' as const,
    maxCount: 1,
    maxSize: 10,
    multiple: false,
    showUploadList: true,
  };
}

export function fileListFromURL(url?: null | string): UploadFile[] {
  const value = reachableAssetURL(url);
  if (!value) {
    return [];
  }
  return [
    {
      name: value.split('/').pop() || 'image',
      status: 'done',
      uid: '-1',
      url: value,
    },
  ];
}

export function fileListToURL(list: unknown): string {
  const files = (Array.isArray(list) ? list : []) as UploadFile[];
  const file = files.find((item) => item.status === 'done') ?? files.at(-1);
  const response = file?.response as { url?: string } | undefined;
  return reachableAssetURL(String(response?.url || file?.url || ''));
}
