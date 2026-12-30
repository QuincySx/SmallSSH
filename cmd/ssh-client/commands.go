package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/platform/localipc"
	"sshclient/internal/shared/client"
	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/transfer"
)

// commandEnv carries what run() resolves from the global flags and hands to a
// subcommand handler. args is the full command line after the flags
// (args[0] is the subcommand name).
type commandEnv struct {
	ctx   context.Context
	c     client.Client
	dir   string
	label string
	args  []string
}

// cmdInit creates the encrypted vault.
func cmdInit(env commandEnv) (int, error) {
	release, e := localipc.Acquire(env.dir)
	if e != nil {
		return 1, e
	}
	defer release()
	p, e := password("创建主密码（至少12字节）: ")
	if e != nil {
		return 1, e
	}
	defer wipe(p)
	confirm, e := password("再次输入: ")
	if e != nil {
		return 1, e
	}
	defer wipe(confirm)
	if string(p) != string(confirm) {
		return 1, errors.New("两次主密码不一致")
	}
	v, e := vault.New(p)
	if e != nil {
		return 1, e
	}
	defer v.Close()
	if e = vault.Save(vault.Path(env.dir), v, true); e != nil {
		return 1, e
	}
	fmt.Println("保险库已创建。接下来运行 host add。")
	return 0, nil
}

// cmdHost handles host options / hardware / group / add.
func cmdHost(env commandEnv) (int, error) {
	args := env.args
	if len(args) == 3 && args[1] == "options" {
		return configureHost(env.ctx, env.c, env.dir, args[2])
	}
	if len(args) >= 3 && args[1] == "hardware" {
		return inspectHardwareCommand(env.ctx, env.c, env.dir, args[2:])
	}
	if len(args) == 4 && args[1] == "group" {
		return cmdHostGroup(env)
	}
	if len(args) != 2 || args[1] != "add" {
		return 2, errors.New("用法: smallssh host add")
	}
	return 0, addHost(env.dir)
}

// cmdHostGroup changes a connection's group while keeping its credentials.
func cmdHostGroup(env commandEnv) (int, error) {
	args := env.args
	owner, e := openOwner(env.ctx, env.dir, "修改 SSH 连接分组")
	if e != nil {
		return 1, e
	}
	defer owner.Close()
	h, e := env.c.CallWithOwner(env.ctx, protocol.Message{Action: "hosts"}, owner)
	if e != nil {
		return 1, e
	}
	var d *vault.Summary
	for _, value := range h.Connections {
		if value.ID == args[2] {
			value := value
			d = &value
			break
		}
	}
	if d == nil {
		return 1, errors.New("连接不存在")
	}
	d.Group = args[3]
	return 0, env.c.PutDetails(env.ctx, *d, owner)
}

// cmdProbe prints the host key fingerprint seen on the network.
func cmdProbe(env commandEnv) (int, error) {
	if len(env.args) != 2 {
		return 2, errors.New("用法: smallssh probe 主机:端口")
	}
	return 0, probe(env.ctx, env.args[1])
}

// cmdBiometric reports that system verification is desktop-only.
func cmdBiometric(commandEnv) (int, error) {
	return 2, errors.New("系统验证改在桌面端「设置 → 安全与解锁」管理；CLI 只使用主密码")
}

// cmdTransfer handles transfer list / pause / resume.
func cmdTransfer(env commandEnv) (int, error) {
	args := env.args
	m := transfer.NewWithClient(env.c)
	if len(args) == 2 && args[1] == "list" {
		b, _ := json.MarshalIndent(m.List(), "", "  ")
		fmt.Println(string(b))
		return 0, nil
	}
	if len(args) == 3 && args[1] == "pause" {
		m.Pause(args[2])
		return 0, nil
	}
	if len(args) == 3 && args[1] == "resume" {
		return 0, m.Run(env.ctx, args[2], env.label)
	}
	return 2, errors.New("用法: smallssh transfer list / smallssh transfer pause 任务ID / smallssh transfer resume 任务ID")
}

// cmdGetPut handles get and put through the persistent transfer queue.
func cmdGetPut(env commandEnv) (int, error) {
	args := env.args
	if len(args) != 4 {
		return 2, errors.New("用法: smallssh get 连接ID /远程路径 本地文件；smallssh put 连接ID 本地文件 /远程路径")
	}
	direction, local, remote := "upload", args[2], args[3]
	if args[0] == "get" {
		direction, local, remote = "download", args[3], args[2]
	}
	m := transfer.NewWithClient(env.c)
	j, e := m.Add(args[1], direction, local, remote)
	if e != nil {
		return 1, e
	}
	fmt.Fprintf(os.Stderr, "传输任务 %s；中断后可用 smallssh transfer resume %s 继续。\n", j.ID, j.ID)
	return 0, m.Run(env.ctx, j.ID, env.label)
}

// cmdAgent starts the local agent; the owner session lives until interrupted.
func cmdAgent(env commandEnv) (int, error) {
	ctx := env.ctx
	local, err := client.NewLocalService(env.dir)
	if err != nil {
		return 1, err
	}
	if err = local.Ensure(ctx); err != nil {
		return 1, err
	}
	owner, err := openOwner(ctx, env.dir, "解锁 SSH 代理")
	if err != nil {
		return 1, err
	}
	prepared, err := local.Client().PrepareOwner(ctx, owner, 8*time.Hour)
	owner.Close()
	if err != nil {
		return 1, err
	}
	defer prepared.Close()
	session, err := prepared.Commit(ctx)
	if err != nil {
		return 1, err
	}
	defer session.Close()
	pin, _ := session.BrokerPublicKeyPin()
	fmt.Fprintln(os.Stderr, "代理已启动。保持此窗口打开；退出会锁定并撤销所有会话。")
	fmt.Fprintln(os.Stderr, "本机代理公钥：", pin)
	select {
	case <-ctx.Done():
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err = session.Lock(cleanup)
		return 0, err
	case <-session.Done():
		return 1, errors.New("本地服务所有者会话已结束，请重新解锁")
	}
}

// cmdHosts lists connection IDs, groups and names.
func cmdHosts(env commandEnv) (int, error) {
	// Discovery needs no master password: without owner proof the broker
	// returns connection IDs, names and groups, never an address, account or
	// automation policy. That is what an automated caller needs to ask for
	// access to a machine it was told about.
	r, e := env.c.Call(env.ctx, protocol.Message{Action: "hosts"})
	if e != nil {
		return 1, e
	}
	for _, h := range r.Connections {
		fmt.Printf("%q\t%q\t%q\n", h.ID, h.Group, h.Name)
	}
	return 0, nil
}

// cmdPending lists pending and running operations after owner verification.
func cmdPending(env commandEnv) (int, error) {
	owner, err := openOwner(env.ctx, env.dir, "查看 SSH 管理信息")
	if err != nil {
		return 1, err
	}
	defer owner.Close()
	r, e := env.c.CallWithOwner(env.ctx, protocol.Message{Action: "pending"}, owner)
	if e != nil {
		return 1, e
	}
	for _, q := range r.Requests {
		fmt.Printf("%s\n状态: %s\n\n", client.Describe(q), q.Status)
	}
	return 0, nil
}

// cmdDecide handles approve, deny and revoke after a terminal confirmation.
func cmdDecide(env commandEnv) (int, error) {
	args := env.args
	if len(args) != 2 {
		return 2, errors.New("请提供完整授权 ID")
	}
	owner, err := openOwner(env.ctx, env.dir, "查看并处理 SSH 授权")
	if err != nil {
		return 1, err
	}
	defer owner.Close()
	r, e := env.c.CallWithOwner(env.ctx, protocol.Message{Action: "status", ID: args[1]}, owner)
	if e != nil {
		return 1, e
	}
	if r.Request == nil {
		return 1, approval.ErrDenied
	}
	fmt.Println(client.Describe(*r.Request))
	tty, e := openTTY()
	if e != nil {
		return 1, e
	}
	fmt.Fprint(os.Stderr, "核对上面的具体操作后，输入 yes 确认本次决定: ")
	answer, e := bufio.NewReader(tty).ReadString('\n')
	tty.Close()
	if e != nil {
		return 1, e
	}
	if strings.TrimSpace(answer) != "yes" {
		return 1, errors.New("已取消授权决定")
	}
	e = env.c.DecideReviewedWithOwner(env.ctx, *r.Request, args[0] == "approve", args[0] == "revoke", owner)
	if e == nil {
		fmt.Println("已处理")
	}
	return 0, e
}

// cmdRemoteOperation handles the single-operation commands that request an
// approval and then stream the result: exec, monitor, shell, ls and replace.
func cmdRemoteOperation(env commandEnv) (int, error) {
	ctx, c, args := env.ctx, env.c, env.args
	op := approval.Operation{Client: env.label}
	ttl := 5 * time.Minute
	if len(args) < 2 {
		return 2, errors.New("缺少连接 ID")
	}
	op.Host = args[1]
	var source *os.File
	switch args[0] {
	case "exec":
		if len(args) != 3 {
			return 2, errors.New("用法: smallssh exec 连接ID '完整命令'")
		}
		op.Kind = "exec"
		op.Command = args[2]
		c.OnLockedCommand = func() {
			fmt.Fprintln(os.Stderr, "请在 SmallSSH 解锁后核对服务器和命令，再确认执行。")
		}
	case "monitor":
		op.Kind = "monitor"
		ttl = 15 * time.Minute
	case "shell":
		if len(args) != 2 {
			return 2, errors.New("用法: smallssh shell 连接ID")
		}
		op.Kind = "shell"
		ttl = 15 * time.Minute
	case "ls":
		if len(args) != 3 {
			return 2, errors.New("用法: smallssh ls 连接ID /绝对路径")
		}
		op.Kind = "list"
		op.Path = args[2]
	case "replace":
		if len(args) != 5 {
			return 2, errors.New("用法: smallssh replace 连接ID 本地文件 /远程路径 原文件SHA256")
		}
		op.Kind = "replace"
		op.Path = args[3]
		op.OriginalHash = args[4]
		var e error
		source, op.ContentHash, e = openReplaceSource(args[2])
		if e != nil {
			return 1, e
		}
		defer source.Close()
	default:
		return 2, errors.New("未知命令；运行 smallssh help 查看用法")
	}
	r, ticket, e := c.Request(ctx, op, ttl)
	if e != nil {
		return 1, e
	}
	writeApprovalNotice(os.Stderr, r)
	if e = c.Wait(ctx, r.ID, ticket); e != nil {
		return 1, e
	}
	cols, rows := 80, 24
	if term.IsTerminal(int(os.Stdin.Fd())) {
		cols, rows, _ = term.GetSize(int(os.Stdin.Fd()))
	}
	stream, e := c.Start(ctx, r.ID, ticket, cols, rows)
	if e != nil {
		return 1, e
	}
	defer stream.Close()
	if op.Kind == "monitor" {
		return streamMonitor(stream)
	}
	if op.Kind == "shell" {
		return streamShell(ctx, stream)
	}
	if op.Kind == "replace" {
		go func() {
			if _, e := io.Copy(stream, source); e != nil {
				stream.Close()
				return
			}
			if stream.End() != nil {
				stream.Close()
			}
		}()
	}
	code, files, e := stream.Copy(os.Stdout, os.Stderr)
	if e != nil {
		return 1, e
	}
	if op.Kind == "list" {
		return 0, json.NewEncoder(os.Stdout).Encode(files)
	}
	return code, nil
}

// openReplaceSource opens the local file for replace and returns it
// rewound, together with its SHA-256. The caller closes the file when err is nil.
func openReplaceSource(name string) (*os.File, string, error) {
	source, e := os.Open(name)
	if e != nil {
		return nil, "", e
	}
	st, e := source.Stat()
	if e != nil {
		source.Close()
		return nil, "", e
	}
	if !st.Mode().IsRegular() {
		source.Close()
		return nil, "", errors.New("只支持上传普通文件")
	}
	h := sha256.New()
	if _, e = io.Copy(h, source); e != nil {
		source.Close()
		return nil, "", e
	}
	if _, e = source.Seek(0, 0); e != nil {
		source.Close()
		return nil, "", e
	}
	return source, hex.EncodeToString(h.Sum(nil)), nil
}

// streamMonitor prints monitor statistics as JSON lines until the stream ends.
func streamMonitor(stream *client.Stream) (int, error) {
	for {
		m, e := stream.Receive()
		if e != nil {
			return 1, e
		}
		if m.Error != "" {
			return 1, errors.New(m.Error)
		}
		if m.Stats != nil {
			b, _ := json.Marshal(m.Stats)
			fmt.Println(string(b))
		}
		if m.Action == "done" {
			return 0, nil
		}
	}
}

// streamShell bridges the local terminal to an interactive shell stream.
func streamShell(ctx context.Context, stream *client.Stream) (int, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return 1, errors.New("交互会话需要终端")
	}
	old, e := term.MakeRaw(int(os.Stdin.Fd()))
	if e != nil {
		return 1, e
	}
	defer term.Restore(int(os.Stdin.Fd()), old)
	stop := watchResize(ctx, stream)
	defer stop()
	go func() { io.Copy(stream, os.Stdin); stream.Close() }()
	returnCode, _, e := stream.Copy(os.Stdout, os.Stderr)
	return returnCode, e
}
