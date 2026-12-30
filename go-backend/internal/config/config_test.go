// config_test.go —— 部署模式判定与无令牌豁免开关的单元测试。
//
// 覆盖三条部署路径的语义边界：
//  1. 本地模式（回环监听、无令牌）→ "local"，前端据此宣称「零上传」；
//  2. 鉴权服务器模式（设 CX_AUTH_TOKEN）→ "server"；
//  3. 无登录公开部署（非回环监听 + CX_ALLOW_NO_TOKEN=1、无令牌）→ "server"（隐私文案必须如实，
//     因为文件同样会上传到服务器；但这是最容易写错的一支——回环监听 + 豁免开关必须仍是 "local"，
//     否则本机用户会看到「文件上传到服务器」的错误文案）。
//
// 注意：config 包变量在 init 时从环境变量读取，测试直接改写包变量来模拟不同部署形态，
// 每个用例结束后恢复原值，避免影响同包其它测试。
package config

import "testing"

// withDeployment 临时改写部署相关包变量以模拟某种部署形态，返回恢复函数。
func withDeployment(host string, token string, allowNoToken bool) (restore func()) {
	oldHost, oldToken, oldAllow := Host, AuthToken, AllowNoToken
	Host, AuthToken, AllowNoToken = host, token, allowNoToken
	return func() { Host, AuthToken, AllowNoToken = oldHost, oldToken, oldAllow }
}

func TestDeployMode(t *testing.T) {
	cases := []struct {
		name        string
		host        string
		token       string
		allowNoTok  bool
		wantMode    string
	}{
		{"本地模式：回环无令牌", "127.0.0.1", "", false, "local"},
		{"本地模式：回环但误设豁免开关，仍是本地", "127.0.0.1", "", true, "local"},
		{"本地模式：localhost 等价回环", "localhost", "", false, "local"},
		{"鉴权服务器模式：设令牌即 server", "0.0.0.0", "abc123", false, "server"},
		{"鉴权服务器模式：回环 + 令牌也算 server（文件路径虽在本地，但按服务器姿态告示）", "127.0.0.1", "abc123", false, "server"},
		{"无登录公开部署：非回环 + 豁免开关 + 无令牌", "0.0.0.0", "", true, "server"},
		{"拒绝公网裸奔：非回环 + 无令牌 + 无豁免（此形态根本不会启动，防御性断言）", "0.0.0.0", "", false, "local"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			restore := withDeployment(tc.host, tc.token, tc.allowNoTok)
			defer restore()
			if got := DeployMode(); got != tc.wantMode {
				t.Errorf("DeployMode() = %q, want %q（host=%q token=%q allowNoToken=%v）",
					got, tc.wantMode, tc.host, tc.token, tc.allowNoTok)
			}
		})
	}
}

func TestIsLoopbackBind(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"127.0.0.1", true},
		{"localhost", true},
		{"::1", true},
		{"[::1]", true},   // IPv6 括号写法
		{"0.0.0.0", false},
		{"192.168.1.10", false},
		{"example.com", false},
		{"", false}, // 空串按非回环处理：监听全部地址等于暴露，宁可从严
	}
	for _, tc := range cases {
		restore := withDeployment(tc.host, "", false)
		if got := IsLoopbackBind(); got != tc.want {
			t.Errorf("IsLoopbackBind() with host %q = %v, want %v", tc.host, got, tc.want)
		}
		restore()
	}
}
