/**
 * 拖放辅助：把浏览器拖入的文件夹递归展开成 File[]。
 *
 * 浏览器把拖入的目录暴露为 FileSystemEntry（DOM 类型里没有 webkitGetAsEntry），
 * 这里只声明实际用到的字段；readEntries 每次只返回一批，需要循环读到空批。
 * 供模型格式转换与查看器共用，避免两处拖拽行为不一致。
 */
export interface FsEntry {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  file?: (success: (file: File) => void, error?: (err: unknown) => void) => void;
  createReader?: () => {
    readEntries: (success: (entries: FsEntry[]) => void, error?: (err: unknown) => void) => void;
  };
}

/** 从 DataTransferItem 同步读取 entry；一旦进入异步，浏览器会清空 DataTransferItem。 */
export function readDroppedEntries(items: DataTransferItem[]): FsEntry[] {
  const entries: FsEntry[] = [];
  for (const item of items) {
    const withEntry = item as DataTransferItem & { webkitGetAsEntry?: () => FsEntry | null };
    if (typeof withEntry.webkitGetAsEntry !== 'function') continue;
    const entry = withEntry.webkitGetAsEntry();
    if (entry) entries.push(entry);
  }
  return entries;
}

/** 递归展开拖入的文件夹；层级限制 6 层防止异常嵌套。 */
export async function collectDroppedFiles(entry: FsEntry, out: File[], depth = 0): Promise<void> {
  if (depth > 6) return;
  if (entry.isFile && entry.file) {
    const file = await new Promise<File | null>((resolve) => {
      entry.file!((value) => resolve(value), () => resolve(null));
    });
    if (file) out.push(file);
    return;
  }
  if (!entry.isDirectory || !entry.createReader) return;
  const reader = entry.createReader();
  const children: FsEntry[] = [];
  for (;;) {
    const batch = await new Promise<FsEntry[]>((resolve) => {
      reader.readEntries((entries) => resolve(entries), () => resolve([]));
    });
    if (batch.length === 0) break;
    children.push(...batch);
  }
  for (const child of children) await collectDroppedFiles(child, out, depth + 1);
}
