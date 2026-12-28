import { useState } from 'react';
import type { FormEvent } from 'react';
import { KeyRound } from 'lucide-react';
import { BrandMark } from './BrandMark';
import { setToken } from '../lib/deploy';

/**
 * LoginGate —— 服务器部署模式（服务端设置了 CX_AUTH_TOKEN）的登录门。
 *
 * 流程：输入部署者提供的访问令牌 → 存入 localStorage → 刷新页面重走启动流程。
 * 令牌正确则进入应用；错误时服务端返回 E_AUTH_INVALID，启动流程会再次渲染本组件并显示提示。
 * 本地模式（无 CX_AUTH_TOKEN）永远不出现此页面。
 */
export function LoginGate({ error }: { error?: string | null }) {
  const [value, setValue] = useState('');

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const token = value.trim();
    if (!token) return;
    setToken(token);
    // 刷新重走启动流程：令牌正确则拿到能力表进入应用，错误则回到本页并显示提示。
    window.location.reload();
  };

  return (
    <div className="app-shell app-shell--booting">
      <div className="boot-error login-gate" role="form" aria-label="访问令牌登录">
        <span className="boot-error__icon"><BrandMark size={40} /></span>
        <h1>需要访问令牌</h1>
        <p>此 OpenShapeBridge 部署在服务器上，输入部署者提供的访问令牌后继续。</p>
        {error ? <p className="login-gate__error" role="alert">{error}</p> : null}
        <form className="login-gate__form" onSubmit={submit}>
          <input
            className="login-gate__input"
            type="password"
            value={value}
            autoFocus
            autoComplete="current-password"
            placeholder="访问令牌"
            aria-label="访问令牌"
            onChange={(event) => setValue(event.target.value)}
          />
          <button type="submit" className="button button--primary" disabled={!value.trim()}>
            <KeyRound size={15} /> 进入
          </button>
        </form>
        <p className="boot-error__hint">令牌由部署者通过环境变量 CX_AUTH_TOKEN 设置，仅保存在你的浏览器本地。</p>
      </div>
    </div>
  );
}
