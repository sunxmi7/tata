import dayjs from 'dayjs';
import timezone from 'dayjs/plugin/timezone';
import utc from 'dayjs/plugin/utc';

dayjs.extend(utc);
dayjs.extend(timezone);

const CHINA_TZ = 'Asia/Shanghai';

export function formatChinaTime(value: unknown, empty = '—') {
  if (value === undefined || value === null || value === '') return empty;
  const parsed = dayjs(String(value));
  if (!parsed.isValid()) return String(value);
  return parsed.tz(CHINA_TZ).format('YYYY-MM-DD HH:mm:ss');
}
