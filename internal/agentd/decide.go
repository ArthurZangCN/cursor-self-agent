package agentd

import "time"

// Action is how an append or create request is carried out.
type Action int

const (
	ActFollowup Action = iota
	ActCLI
	ActLogin
	ActSteer
)

// CLIState is what the node has learned about cursor-agent login.
type CLIState int

const (
	CLIUnknown CLIState = iota
	CLIReady
	CLILoggedOut
)

const loginDetail = "WSL 里的 cursor-agent 还不能执行命令。请在 WSL 运行 cursor-agent login 后重试。正在进行的会话仍可追加文字，模型和模式要等登录后才能切换。"

// turnIsLive is true only while a hook from the last few seconds says the
// turn is running, or the transcript itself still says running.
// A hook flag that is left behind after the turn ends must not trap a message.
func turnIsLive(fileStatus, hookStatus string, hookAge time.Duration) bool {
	if hookStatus == "running" && hookAge >= 0 && hookAge < 20*time.Second {
		return true
	}
	return fileStatus == "running"
}

// Decide picks follow-up, a CLI run, or a login error.
// A running IDE turn stays with that agent. An idle session is resumed with
// cursor-agent and the model chosen on the phone. Resumed runs do not pass
// --force, so the agent cannot auto-approve an unbounded scan.
func Decide(running bool, source, mode, model string, cli CLIState) (Action, bool, string) {
	if mode == "" {
		mode = "agent"
	}
	if source != "cli" && running {
		detail := "已送入当前这轮，马上处理。"
		if model != "" || mode != "agent" {
			detail += "模型和模式要等这轮结束后才能更换。"
		}
		return ActSteer, false, detail
	}
	if cli == CLILoggedOut {
		return ActLogin, false, loginDetail
	}
	detail := "已在这个会话里开始执行。"
	if model != "" {
		detail = "已用 " + model + " 在这个会话里开始执行。"
	}
	return ActCLI, false, detail
}
