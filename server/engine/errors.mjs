/**
 * 稳定的错误码：后端各层只抛出 ConversionError，
 * 由路由层统一序列化为 { ok: false, code, message, hint }。
 */
export class ConversionError extends Error {
  /**
   * @param {string} code 稳定的机器可读错误码
   * @param {string} message 面向用户的中文说明
   * @param {{ hint?: string, status?: number, cause?: unknown }} [options]
   */
  constructor(code, message, options = {}) {
    super(message);
    this.name = 'ConversionError';
    this.code = code;
    this.hint = options.hint ?? '';
    this.status = options.status ?? 400;
    if (options.cause) this.cause = options.cause;
  }
}

export const ERROR_HINTS = {
  E_BRIDGE_REQUIRED:
    '原生 CAD 格式需要已授权的桥接引擎。请安装 DATKIT CrossManager Advanced 并配置 CX_CROSSMANAGER_CMD，或配置自定义 CX_BRIDGE_CMD。',
  E_FILE_TOO_LARGE: 'STL 等所有输入文件上限为 100 MB，请压缩网格或拆分模型后重试。',
  E_EMPTY_FILE: '文件内容为空或不完整，无法转换。请检查源文件并重新导出。',
  E_UNSUPPORTED_FORMAT: '文件格式无法识别，请检查文件格式后重试。',
  E_STL_FORMAT: 'STL 网格数据异常、破损或无法解析。请在建模软件中修复或重新导出模型。',
  E_MESH_TOO_DENSE: '模型复杂度超过当前处理限制。请先在建模软件中减面，再导出 STL 进行转换。',
  E_IGES_READ: '文件可能已损坏或不是有效的 IGES。请用原建模软件重新导出 IGES（推荐 5.3）后重试。',
  E_IGES_EMPTY_GEOMETRY: '文件中未发现可用的三维曲面或实体，请确认导出的是三维模型后再试。',
  E_TIMEOUT: '转换暂时未完成，请稍后重试；可尝试简化模型后再执行。',
  E_OUTPUT_EXPIRED: '下载链接已过期，请重新提交转换任务。',
  E_OUTPUT_WRITE: '转换失败，未能生成可下载文件。请检查本机磁盘空间与目录权限后重试。',
  E_NETWORK: '上传中断，请检查本机服务是否仍在运行后重试。',
  E_ARCHIVE_ENCRYPTED: '压缩包无法读取，请检查文件是否损坏或设有密码；首期不支持加密压缩包。',
  E_ARCHIVE_NESTED: '压缩包内含无法处理的嵌套压缩包，请解压后单独上传模型文件。',
  E_ARCHIVE_TOO_MANY_FILES: '压缩包内容超过 50 个文件，请精简内容或分批上传。',
  E_ARCHIVE_CORRUPTED: '压缩包无法读取，请检查文件是否损坏或设有密码，重新打包后上传。',
};

/** 把任意异常规整成 { code, message, hint }，避免把底层堆栈泄漏给前端。 */
export function toPublicError(error) {
  if (error instanceof ConversionError) {
    return {
      code: error.code,
      message: error.message,
      hint: error.hint || ERROR_HINTS[error.code] || '',
    };
  }
  return {
    code: 'E_INTERNAL',
    message: '转换引擎遇到未预期的问题，任务已安全停止。',
    hint: '请重试；若问题持续出现，请检查源文件是否完整。',
  };
}
