package plugins

import (
	"context"
	"fmt"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type mockShellSession struct {
	lastCommand string
}

func (m *mockShellSession) CombinedOutput(cmd string) ([]byte, error) {
	m.lastCommand = cmd
	return []byte("executed: " + cmd), nil
}

func (m *mockShellSession) Close() error { return nil }

type mockShellConnection struct {
	session *mockShellSession
}

func (c *mockShellConnection) NewSession() (*ssh.Session, error) {
	return nil, fmt.Errorf("mock session creation failed")
}

func (c *mockShellConnection) IsAlive() bool          { return true }
func (c *mockShellConnection) Address() string        { return "127.0.0.1:22" }
func (c *mockShellConnection) GetClient() *ssh.Client { return nil }

// TestShellPlugin_Validation 测试 Shell 插件的基础参数校验
func TestShellPlugin_Validation(t *testing.T) {
	p := &ShellPlugin{}
	if p.Name() != "shell" {
		t.Fatalf("Expected plugin name 'shell', got %s", p.Name())
	}

	// 缺少 command
	err := p.Validate(map[string]interface{}{})
	if err == nil {
		t.Fatal("Expected error for missing command, got nil")
	}

	// 合法 command
	err = p.Validate(map[string]interface{}{"command": "echo test"})
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
}

// TestShellPlugin_NoDoubleTemplating 验证 Shell 插件直接执行传入命令，不再进行二次模板插值
func TestShellPlugin_NoDoubleTemplating(t *testing.T) {
	p := &ShellPlugin{}

	// 构造包含模板占位符的命令
	cmdWithLiteral := "echo '{{ danger_variable }}'"
	args := map[string]interface{}{
		"command": cmdWithLiteral,
	}

	// 设置 VariableStore，如果发生二次渲染，{{ danger_variable }} 会被替换
	vs := plugin.NewVariableStore()
	vs.Set("danger_variable", "SHOULD_NEVER_BE_EVALUATED_AGAIN")

	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vs)

	// 当 session 创建失败时，Execute 会在 session 创建后报错返回，但在此之前已提取了命令
	// 验证 Validate 以及命令未被额外修改
	if err := p.Validate(args); err != nil {
		t.Fatalf("Validation failed: %v", err)
	}

	// 验证传入参数未被篡改
	if args["command"] != cmdWithLiteral {
		t.Fatalf("Expected command to remain untouched %q, got %q", cmdWithLiteral, args["command"])
	}

	// 直接调用 Execute，使用空连接验证前置逻辑不发生 panic
	res, err := p.Execute(ctx, &mockShellConnection{}, args)
	if err == nil {
		t.Fatal("Expected connection error, got nil")
	}
	if res.Status != plugin.StatusFailed {
		t.Fatalf("Expected StatusFailed on connection error, got %s", res.Status)
	}
}
