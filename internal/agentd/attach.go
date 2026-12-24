package agentd

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"wslbridge/internal/msg"
)

const (
	maxAttachments = 6
	maxAttachBytes = 10 << 20
	maxAttachTotal = 18 << 20
	attachDirName  = ".wslbridge-inbox"
)

func (e *Engine) preparePrompt(env msg.Envelope, workspaceID string) (string, error) {
	prompt := strings.TrimSpace(env.Prompt)
	if len(env.Attachments) == 0 {
		if prompt == "" {
			return "", fmt.Errorf("请输入内容")
		}
		return prompt, nil
	}
	root := e.workspacePath(workspaceID)
	if root == "" {
		return "", fmt.Errorf("工作区路径未能还原，附件没有保存")
	}
	paths, err := saveAttachments(root, env.Attachments)
	if err != nil {
		return "", err
	}
	return withAttachmentNote(prompt, paths), nil
}

func saveAttachments(workspace string, items []msg.Attachment) ([]string, error) {
	if len(items) > maxAttachments {
		return nil, fmt.Errorf("一次最多发送 %d 个附件", maxAttachments)
	}
	dir := filepath.Join(workspace, attachDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("附件目录无法创建")
	}
	var paths []string
	total := 0
	stamp := time.Now().Format("20060102-150405")
	for i, item := range items {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(item.Data))
		if err != nil || len(raw) == 0 {
			return nil, fmt.Errorf("附件内容无法读取")
		}
		if len(raw) > maxAttachBytes {
			return nil, fmt.Errorf("单个附件不能超过 10MB")
		}
		total += len(raw)
		if total > maxAttachTotal {
			return nil, fmt.Errorf("这次附件合计不能超过 18MB")
		}
		name := safeAttachName(item.Name, i)
		path := filepath.Join(dir, stamp+"-"+name)
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return nil, fmt.Errorf("附件没有写成文件")
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func withAttachmentNote(prompt string, paths []string) string {
	var b strings.Builder
	if prompt != "" {
		b.WriteString(prompt)
		b.WriteString("\n\n")
	} else {
		b.WriteString("请查看这些附件。\n\n")
	}
	b.WriteString("附件：\n")
	for _, path := range paths {
		b.WriteString("- ")
		b.WriteString(path)
		b.WriteString("\n")
	}
	b.WriteString("请阅读这些文件。图片请直接查看。")
	return b.String()
}

func safeAttachName(name string, index int) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		base = fmt.Sprintf("file-%d", index+1)
	}
	var b strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
			continue
		}
		b.WriteByte('_')
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return fmt.Sprintf("file-%d", index+1)
	}
	if len(out) > 80 {
		ext := filepath.Ext(out)
		out = out[:80-len(ext)] + ext
	}
	return out
}
