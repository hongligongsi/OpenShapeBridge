// auth_test.go —— 服务器部署模式的访问令牌与 Host 白名单回归。
//
// 覆盖三块安全语义（与 docs/docker-deployment.md 的部署约定一一对应）：
//  1. 设置 CX_AUTH_TOKEN 后，除 /api/health 外全部 API 需携带正确令牌；
//  2. 令牌可从 Authorization: Bearer、X-Auth-Token、?token= 三处传入（SSE / 下载依赖查询参数）；
//  3. CX_ALLOWED_HOSTS 白名单决定 Host 头放行范围，未配置时保持仅本机回环。
//
// config 的变量是包级全局量，测试通过「改值 + t.Cleanup 还原」切换模式；
// Handler 在每个请求时读取这些变量，因此共享的 testBase 服务器无需重启。
package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"openshapebridge/internal/config"
)

// withAuth 在测试期间设置访问令牌，测试结束后还原（包括空值）。
func withAuth(t *testing.T, token string) {
	t.Helper()
	prev := config.AuthToken
	config.AuthToken = token
	t.Cleanup(func() { config.AuthToken = prev })
}

// withAllowedHosts 在测试期间设置 Host 白名单，测试结束后还原。
func withAllowedHosts(t *testing.T, hosts string) {
	t.Helper()
	prev := config.AllowedHosts
	config.AllowedHosts = hosts
	t.Cleanup(func() { config.AllowedHosts = prev })
}

// authRequest 通过 httptest 直接调用 App.Handler，可自定义 Host 与请求头。
// 相比对 testBase 发真实 HTTP，这里能精确控制 Host 头且不受共享服务器端口影响。
func authRequest(t *testing.T, method, path, host string, headers map[string]string) *http.Response {
	t.Helper()
	app, err := NewApp(t.TempDir())
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	req := httptest.NewRequest(method, path, nil)
	if host != "" {
		req.Host = host
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec.Result()
}

func TestAuthTokenRequired(t *testing.T) {
	withAuth(t, "sekrit-token")

	cases := []struct {
		name    string
		path    string
		headers map[string]string
		want    int
	}{
		{"无令牌被拦", "/api/capabilities", nil, 401},
		{"Bearer 正确放行", "/api/capabilities", map[string]string{"Authorization": "Bearer sekrit-token"}, 200},
		{"X-Auth-Token 放行", "/api/capabilities", map[string]string{"X-Auth-Token": "sekrit-token"}, 200},
		{"查询参数放行（SSE / 下载）", "/api/jobs?token=sekrit-token", nil, 200},
		{"令牌错误被拦", "/api/capabilities", map[string]string{"Authorization": "Bearer wrong"}, 401},
		{"Bearer 空值被拦", "/api/capabilities", map[string]string{"Authorization": "Bearer "}, 401},
		{"健康检查豁免", "/api/health", nil, 200},
		{"静态页面不拦（登录页可加载）", "/", nil, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := authRequest(t, "GET", tc.path, "127.0.0.1", tc.headers)
			defer res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("%s：status=%d 期望 %d", tc.path, res.StatusCode, tc.want)
			}
		})
	}
}

func TestAuthErrorCodes(t *testing.T) {
	withAuth(t, "sekrit-token")

	res := authRequest(t, "GET", "/api/capabilities", "127.0.0.1", nil)
	defer res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("status=%d", res.StatusCode)
	}
	var payload map[string]any
	if err := decodeJSONBody(res, &payload); err != nil {
		t.Fatalf("解析错误响应失败：%v", err)
	}
	// 错误响应是扁平结构：{"ok":false,"code":"E_AUTH_REQUIRED",...}（见 writeErrCode）。
	if code, _ := payload["code"].(string); code != "E_AUTH_REQUIRED" {
		t.Fatalf("错误码=%q 期望 E_AUTH_REQUIRED", code)
	}

	res2 := authRequest(t, "GET", "/api/capabilities", "127.0.0.1", map[string]string{"Authorization": "Bearer nope"})
	defer res2.Body.Close()
	if err := decodeJSONBody(res2, &payload); err != nil {
		t.Fatalf("解析错误响应失败：%v", err)
	}
	if code, _ := payload["code"].(string); code != "E_AUTH_INVALID" {
		t.Fatalf("错误码=%q 期望 E_AUTH_INVALID", code)
	}
}

func TestAuthModeFlagsInCapabilities(t *testing.T) {
	withAuth(t, "sekrit-token")
	res := authRequest(t, "GET", "/api/capabilities", "127.0.0.1", map[string]string{"Authorization": "Bearer sekrit-token"})
	defer res.Body.Close()
	var payload map[string]any
	if err := decodeJSONBody(res, &payload); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if payload["authRequired"] != true {
		t.Fatalf("authRequired 应为 true：%v", payload["authRequired"])
	}
	if payload["deployMode"] != "server" {
		t.Fatalf("deployMode 应为 server：%v", payload["deployMode"])
	}

	// 本地模式：无令牌时 authRequired=false、deployMode=local。
	withAuth(t, "")
	res2 := authRequest(t, "GET", "/api/capabilities", "127.0.0.1", nil)
	defer res2.Body.Close()
	if err := decodeJSONBody(res2, &payload); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if payload["authRequired"] != false || payload["deployMode"] != "local" {
		t.Fatalf("本地模式标志异常：%v %v", payload["authRequired"], payload["deployMode"])
	}
}

func TestAllowedHostsWhitelist(t *testing.T) {
	withAuth(t, "")
	withAllowedHosts(t, "converter.example.com")

	cases := []struct {
		host string
		want int
	}{
		{"converter.example.com", 200},
		{"converter.example.com:8443", 200},
		{"evil.example", 403},
		{"127.0.0.1", 403}, // 配置白名单后回环不再默认放行，必须显式列入
		{"", 403},
	}
	for _, tc := range cases {
		res := authRequest(t, "GET", "/api/health", tc.host, nil)
		if res.StatusCode != tc.want {
			t.Fatalf("Host=%q status=%d 期望 %d", tc.host, res.StatusCode, tc.want)
		}
		res.Body.Close()
	}
}

func TestAllowedHostsWildcard(t *testing.T) {
	withAuth(t, "")
	withAllowedHosts(t, "  *  ")
	for _, host := range []string{"anything.example", "127.0.0.1", "converter.example.com:443"} {
		res := authRequest(t, "GET", "/api/health", host, nil)
		if res.StatusCode != 200 {
			t.Fatalf("Host=%q 在 * 白名单下应放行，实际=%d", host, res.StatusCode)
		}
		res.Body.Close()
	}
}

// decodeJSONBody 读取响应体并解析 JSON（错误响应形如 {"ok":false,"error":{...}}）。
func decodeJSONBody(res *http.Response, out *map[string]any) error {
	return json.NewDecoder(res.Body).Decode(out)
}
