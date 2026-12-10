package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Seat 是一个跨厂商席位：用哪家命令行、什么模型与档位。
// 与 poteto-mode/harness/seats.json 同一格式，seat 程序按它调用，本程序按它核对。
type Seat struct {
	Tool   string `json:"tool"` // codex、claude、agy
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type SeatTable struct {
	Seats map[string]Seat `json:"seats"`
}

func loadSeats(root string) (SeatTable, error) {
	var t SeatTable
	b, err := os.ReadFile(filepath.Join(root, "seat", "seats.json"))
	if os.IsNotExist(err) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(b, &t)
}

// SeatRecord 是 seat 程序每试一个席位写下的一行。
type SeatRecord struct {
	Time     time.Time `json:"time"`
	From     Tool      `json:"from"`
	Parent   string    `json:"parent"`
	Role     string    `json:"role"`
	Asked    string    `json:"asked"` // 调用方要的席位
	Seat     string    `json:"seat"`  // 这一次实际试的席位
	Model    string    `json:"model"` // 调用当时席位表里的模型与档位
	Effort   string    `json:"effort"`
	Session  string    `json:"session"`
	OK       bool      `json:"ok"`
	Failure  string    `json:"failure,omitempty"`
	Fallback bool      `json:"fallback"`
}

var seatTools = map[string]Tool{"codex": Codex, "claude": ClaudeCode, "agy": Antigravity}

// seatDispatches 把成功的席位调用与被调一方的会话记录对上，核对实跑模型。
// 失败的尝试不算派发，单独计入退路统计。
func seatDispatches(logPath string, win Window, seats SeatTable, actual func(Tool, string) runs) ([]Dispatch, []SeatRecord) {
	var out []Dispatch
	var failed []SeatRecord
	eachLine(logPath, func(b []byte) bool {
		var r SeatRecord
		if !unmarshal(b, &r) || !win.has(r.Time) {
			return true
		}
		if !r.OK {
			failed = append(failed, r)
			return true
		}
		s := seats.Seats[r.Seat]
		ct := seatTools[s.Tool]
		d := Dispatch{
			Tool: r.From, ChildTool: ct, Via: "seat", Time: r.Time, Parent: r.Parent,
			Child: r.Session, Type: r.Role + ":" + r.Seat,
		}
		d.setRuns(actual(ct, r.Session))
		// 按调用当时记下的模型核对；旧记录没有时才查现在的席位表。
		w := Want{Model: r.Model, Effort: r.Effort}
		if w.Model == "" {
			w = Want{Model: s.Model, Effort: s.Effort}
		}
		d.Want = w.String()
		if r.Fallback {
			d.Type += "（退路，原席位 " + r.Asked + "）"
		}
		d.Verdict = verdictOK
		if len(d.Runs) == 0 {
			d.Verdict = verdictMissing
		}
		for _, x := range d.Runs {
			if !w.matches(ct, x.model, x.effort, modelRun{}) {
				d.Verdict = verdictMismatch
			}
		}
		out = append(out, d)
		return true
	})
	return out, failed
}
