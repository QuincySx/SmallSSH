package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/term"
	"sshclient/internal/core/vault"
	"sshclient/internal/platform/hardware"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
)

const help = `SmallSSH · 开发预览版

用法: smallssh [--data-dir 私有目录] <命令>
 init                          创建加密保险库
 host add                      添加或更新连接（需先关闭代理）
 host options 连接ID           从 stdin JSON 修改 terminal/network/hardware（所有者验证）
 host hardware 模块 [序列号]   读取 PKCS#11 令牌与公钥；选定令牌后读取本地 PIN
 tunnel local|remote|socks5 连接ID 回环监听地址 [目标主机:端口]
                               创建需批准的 TCP 隧道；Ctrl+C 关闭
 host group 连接ID 分组名       保留凭据并修改分组（需代理运行）
 probe 主机:端口               查看主机指纹；请通过服务器控制台另行核对
 agent                         启动代理；主密码仅从本地终端读取
 hosts                         列出连接 ID、分组与名称（无需主密码；不含地址与账号）
 monitor 连接ID                 连续 Linux 监控（JSON 行）
 docker logs/terminal [选项] 连接ID 完整容器ID
                               容器日志或交互终端，需指定 --engine
 docker plan/update [选项] 连接ID 项目名
                               预览 / 更新 Compose，需绑定配置与计划摘要
 transfer list                  查看持久化传输队列
 transfer resume 任务ID          校验并断点继续（可复用客户端会话）
 pending                       所有者验证后查看待授权和运行中的操作
 mcp                           Agent 工具（stdio），等待桌面同意后连接
 session serve [选项] 连接ID [read|guarded|maintenance|full] [2h] [15m]
                               常驻 JSON 行客户端；进程退出即撤销会话
 session maintenance [--read-root /绝对路径] 连接ID
                               一次批准系统检查、指定来源备份与 APT 升级预览
 session exec 连接ID [2h] [15m] 连续命令，获批后每行一条；:quit 退出
 --broker-key sha256:...        可选：显式固定可信所有者界面的代理公钥
 SSH_CLIENT_BROKER_KEY=sha256:... 覆盖首次可信解锁建立的本机配对
 approve ID / deny ID          核对完整操作并用主密码授权或拒绝
 revoke ID                     用主密码撤销授权并关闭连接
 exec 连接ID                   连续执行命令，复用本进程的已批准会话
 exec 连接ID '完整命令'        单次授权执行；多次运行不会共享授权
 shell 连接ID                  申请最长15分钟的完整交互会话
 ls 连接ID /绝对路径           浏览远程目录
 get 连接ID /远程路径 本地文件 下载（不覆盖本地文件）
 put 连接ID 本地文件 /远程路径 上传（绑定内容，不覆盖远程文件）
 replace 连接ID 本地文件 /远程路径 原文件SHA256
                               核对原内容、保留旧副本并原子覆盖

AI 工具入口为 smallssh mcp。首次 connect 等待桌面审批，同意后即可执行操作。
已连接会话内的审核在当前 exec 等待。JSON 行和 SDK 也可使用受控会话。
会话仅绑定当前进程实例和活连接；断线、重启后生成新密钥并重新批准。
维护准备到期即结束；其他会话自然过期可申请原范围续期。
待确认操作由桌面显示授权窗口。
允许 exec/shell 即允许该 SSH 账户权限范围内的操作。主密码不要写进参数。
`

func main() {
	if hardware.MaybeWorker() {
		return
	}
	code, e := run()
	if e != nil {
		fmt.Fprintln(os.Stderr, "smallssh: 错误:", e)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
func run() (int, error) {
	fs := flag.NewFlagSet("smallssh", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), help+"\n选项:\n")
		fs.PrintDefaults()
	}
	dir := fs.String("data-dir", localipc.DefaultDir(), "私有数据目录")
	biometric := fs.Bool("biometric", false, "已停用：系统验证只在桌面端使用")
	label := fs.String("client", "CLI", "申请方标签（未经身份验证）")
	sessionFile := fs.String("session", "", "已停用：会话文件不能跨进程复用")
	brokerKey := fs.String("broker-key", os.Getenv("SSH_CLIENT_BROKER_KEY"), "可选：显式固定可信所有者的代理公钥 sha256:...（默认使用本机配对）")
	if e := fs.Parse(os.Args[1:]); e != nil {
		return 2, e
	}
	args := fs.Args()
	// System verification can be raised by any process that runs the CLI in a
	// terminal it controls, with whatever prompt it likes; it now lives only in
	// the desktop app, which shows what is being authorised.
	if *biometric {
		return 2, errors.New("--biometric 已停用：系统验证（Touch ID 等）只在桌面端使用；CLI 请在本机终端输入主密码")
	}
	if len(args) == 0 || args[0] == "help" {
		fmt.Print(help)
		return 0, nil
	}
	ctx, cancel := signal.NotifyContext(context.Background(), shutdownSignals...)
	defer cancel()
	c := client.Client{Dir: *dir, BrokerKey: *brokerKey}
	sessionFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "session" {
			sessionFlagSet = true
		}
	})
	selectedSession := sessionForCommand(args, *sessionFile, sessionFlagSet, os.Getenv("SSH_CLIENT_SESSION"))
	if selectedSession != "" {
		return 1, client.ErrSessionNotExportable
	}

	env := commandEnv{ctx: ctx, c: c, dir: *dir, label: *label, args: args}
	switch args[0] {
	case "tunnel":
		return tunnelCommand(ctx, c, *label, args[1:])
	case "docker":
		return dockerCommand(ctx, c, *label, args[1:])
	case "mcp":
		if len(args) != 1 {
			return 2, errors.New("用法: smallssh mcp")
		}
		return 0, serveAgentTools(ctx, c, *label, os.Stdin, os.Stdout)
	case "session":
		return sessionCommand(ctx, c, *label, args[1:])
	case "exec":
		if len(args) == 2 {
			return execSession(ctx, c, *label, args[1:], os.Stdin, os.Stdout, os.Stderr)
		}
	case "init":
		return cmdInit(env)
	case "host":
		return cmdHost(env)
	case "probe":
		return cmdProbe(env)
	case "biometric":
		return cmdBiometric(env)
	case "transfer":
		return cmdTransfer(env)
	case "get", "put":
		return cmdGetPut(env)
	case "agent":
		return cmdAgent(env)
	case "hosts":
		return cmdHosts(env)
	case "pending":
		return cmdPending(env)
	case "approve", "deny", "revoke":
		return cmdDecide(env)
	}
	return cmdRemoteOperation(env)
}

func addHost(dir string) error {
	release, e := localipc.Acquire(dir)
	if e != nil {
		return e
	}
	defer release()
	pass, e := password("解锁保险库: ")
	if e != nil {
		return e
	}
	defer wipe(pass)
	v, e := vault.Read(vault.Path(dir), pass)
	if e != nil {
		return e
	}
	defer v.Close()
	tty, e := openTTY()
	if e != nil {
		return e
	}
	defer tty.Close()
	reader := bufio.NewReader(tty)
	ask := func(label string) string {
		fmt.Fprint(os.Stderr, label)
		s, _ := reader.ReadString('\n')
		return strings.TrimSpace(s)
	}
	p := vault.Profile{ID: ask("连接 ID（唯一；相同ID会更新）: "), Name: ask("显示名称: "), Group: ask("连接分组（可空）: "), Host: ask("服务器地址: "), Port: 22, User: ask("SSH 用户: "), Fingerprint: ask("已通过可信渠道核对的 SHA256 主机指纹: "), Auth: ask("登录方式 password / key / agent: ")}
	port := ask("端口（默认22）: ")
	if port != "" {
		if _, e = fmt.Sscan(port, &p.Port); e != nil {
			return e
		}
	}
	switch p.Auth {
	case "password":
		b, e := password("SSH 密码: ")
		if e != nil {
			return e
		}
		p.Password = string(b)
		wipe(b)
	case "key":
		name := ask("私钥文件路径: ")
		f, e := os.Open(name)
		if e != nil {
			return e
		}
		b, e := io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		if e != nil {
			return e
		}
		p.PrivateKey = string(b)
		wipe(b)
		b, e = password("私钥口令（没有则回车）: ")
		if e != nil {
			return e
		}
		p.KeyPassphrase = string(b)
		wipe(b)
	case "agent":
		p.AgentFingerprint = ask("指定 SSH 代理公钥 SHA256 指纹: ")
	}
	if e = v.Put(p); e != nil {
		return e
	}
	return vault.Save(vault.Path(dir), v, false)
}
func probe(ctx context.Context, addr string) error {
	if _, _, e := net.SplitHostPort(addr); e != nil {
		return errors.New("请提供 主机:端口，例如 example.com:22")
	}
	c, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", addr)
	if e != nil {
		return e
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	seen := false
	_, _, _, e = ssh.NewClientConn(c, addr, &ssh.ClientConfig{User: "fingerprint-probe", HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		seen = true
		fmt.Println(ssh.FingerprintSHA256(k))
		return errors.New("probe complete")
	}})
	if seen {
		fmt.Fprintln(os.Stderr, "这是网络探测结果，尚未验证；请与服务器控制台显示的指纹比对后录入。")
		return nil
	}
	return e
}
func password(prompt string) ([]byte, error) {
	f, e := openTTY()
	if e != nil {
		return nil, e
	}
	defer f.Close()
	fmt.Fprint(os.Stderr, prompt)
	p, e := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(os.Stderr)
	return p, e
}
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func openOwner(_ context.Context, dir string, reason string) (*vault.Session, error) {
	pass, err := password(reason + " · 主密码: ")
	if err != nil {
		return nil, err
	}
	defer wipe(pass)
	return vault.Read(vault.Path(dir), pass)
}
