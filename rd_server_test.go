package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestRDInitEnv(t *testing.T) {
	s := &Session{ID: t.Name(), Host: "one", sshClient: new(ssh.Client), sftpClient: new(sftp.Client)}
	t.Cleanup(func() { rdPrepared.take(rdTargetOf(s)) })
	var probes, checks int
	var probeErr, checkErr error
	stubDetect := func(*Session) (rdEnvInfo, error) {
		probes++
		return rdEnvInfo{Display: ":1"}, probeErr
	}
	stubEnsure := func(_ *Session, env *rdEnvInfo) error {
		checks++
		if env.Display != ":1" {
			t.Fatal("missing display")
		}
		return checkErr
	}
	run := func(prepare bool, wantStatus, wantProbes, wantChecks int) {
		t.Helper()
		_, status, err := rdInitEnv(s, prepare, stubDetect, stubEnsure)
		if status != wantStatus || (err == nil) != (status == 200) || probes != wantProbes || checks != wantChecks {
			t.Fatalf("status=%d err=%v probes=%d checks=%d", status, err, probes, checks)
		}
	}
	run(true, 200, 1, 1)
	run(false, 200, 1, 2)
	run(false, 200, 2, 3)
	run(true, 200, 3, 4)
	checkErr = errors.New("ensure failed")
	run(false, 500, 3, 5)
	run(true, 500, 4, 6)
	checkErr = nil
	run(false, 200, 5, 7)
	run(true, 200, 6, 8)
	probeErr = errors.New("detect failed")
	run(true, 400, 7, 8)
	probeErr = nil
	run(false, 200, 8, 9)
}

func TestRDPreparedIsolation(t *testing.T) {
	c := make(rdEnvCache)
	key := rdTargetOf(&Session{ID: "one", Host: "a", Port: 22, User: "u"})
	for name, change := range map[string]func(*rdTarget){
		"session": func(k *rdTarget) { k.sess = new(Session) },
		"client":  func(k *rdTarget) { k.client = new(ssh.Client) },
		"host":    func(k *rdTarget) { k.host = "b" },
		"port":    func(k *rdTarget) { k.port++ },
		"user":    func(k *rdTarget) { k.user = "other" },
		"home":    func(k *rdTarget) { k.home = "/other" },
	} {
		c.store(key, rdEnvInfo{})
		other := key
		change(&other)
		if _, hit := c.take(other); hit {
			t.Errorf("unexpected hit across %s", name)
		}
	}
	c.store(key, rdEnvInfo{})
	rdPreparedMu.Lock()
	c[key.id].expires = time.Now().Add(-time.Second)
	rdPreparedMu.Unlock()
	if _, hit := c.take(key); hit {
		t.Fatal("expired hit")
	}
	c.store(key, rdEnvInfo{})
	results := make(chan bool, 16)
	for range cap(results) {
		go func() { _, hit := c.take(key); results <- hit }()
	}
	hits := 0
	for range cap(results) {
		if <-results {
			hits++
		}
	}
	if hits != 1 {
		t.Fatalf("concurrent hits=%d", hits)
	}
}

func TestRDStatsCoalesceWithoutWaitingForVideo(t *testing.T) {
	q := rdVideoQueue{frames: make(chan []byte, 1)}
	frame := make([]byte, rdVideoHeaderLen+1)
	frame[0] = 1
	q.push(frame)
	stats := make(rdLatestJSON, 1)
	for i := 0; i < 100; i++ {
		payload := []byte(fmt.Sprintf(`{"type":"stats","n":%d}`, i))
		_, err := q.forwardJSON(payload, stats, func([]byte) error {
			t.Fatal("stats unexpectedly written synchronously")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(stats) != 1 {
		t.Fatalf("pending stats=%d, want one merged value", len(stats))
	}
	var got struct {
		N int `json:"n"`
	}
	if err := json.Unmarshal(<-stats, &got); err != nil || got.N != 99 {
		t.Fatalf("latest stats=%+v err=%v", got, err)
	}
	if len(q.frames) != 1 {
		t.Fatal("stats path consumed or blocked on video queue")
	}
	<-q.frames
	q.pending.Done()
	q.pending.Wait()
}

func TestRDOrderedJSON(t *testing.T) {
	for _, payload := range []string{`{"type":"config"}`, `{"type":"error"}`, `{"type":"clipboard"}`, `{"type":"unknown"}`, `{"type":"stats"}x`} {
		t.Run(payload, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := rdVideoQueue{frames: make(chan []byte, 1)}
				stats := make(rdLatestJSON, 1)
				var written string
				go func() {
					q.push(make([]byte, rdVideoHeaderLen))
					isError, err := q.forwardJSON([]byte(payload), stats, func(b []byte) error {
						written = string(b)
						return nil
					})
					if err != nil || isError != (payload == `{"type":"error"}`) {
						t.Errorf("isError=%t err=%v", isError, err)
					}
				}()
				<-q.frames
				synctest.Wait()
				if written != "" || len(stats) != 0 {
					t.Error("有序消息越过了在写视频帧")
				}
				q.pending.Done()
				synctest.Wait()
				if written != payload {
					t.Fatalf("written=%q", written)
				}
			})
		})
	}
}

func TestRDPongDoesNotBlockInputProducer(t *testing.T) {
	pongs := make(rdLatestJSON, 1)
	for i := 0; i < 100; i++ {
		if err := pongs.pong(i); err != nil {
			t.Fatal(err)
		}
	}
	var got struct {
		Type string `json:"type"`
		T    int    `json:"t"`
	}
	if len(pongs) != 1 {
		t.Fatalf("pending pongs=%d, want one", len(pongs))
	}
	if err := json.Unmarshal(<-pongs, &got); err != nil || got.Type != "pong" || got.T != 99 {
		t.Fatalf("latest pong=%+v err=%v", got, err)
	}
}

func TestRDVideoQueue(t *testing.T) {
	for _, depth := range []int{1, 4} {
		q := rdVideoQueue{frames: make(chan []byte, depth)}
		push := func(key, id byte) {
			p := make([]byte, rdVideoHeaderLen+1)
			p[0], p[rdVideoHeaderLen] = key, id
			q.push(p)
		}
		push(1, 1)
		if depth == 4 {
			for i := byte(2); i <= 5; i++ {
				push(0, i)
			}
			if !q.waitKey || len(q.frames) != depth {
				t.Fatal("队列溢出后未等待关键帧")
			}
			<-q.frames
			q.pending.Done()
			push(0, 6)
			if len(q.frames) != 3 {
				t.Fatal("转发了参考链断开的帧")
			}
		}
		push(1, 7)
		if len(q.frames) != 1 || (<-q.frames)[rdVideoHeaderLen] != 7 || q.waitKey {
			t.Fatal("未切换到最新完整帧")
		}
		q.pending.Done()
		q.pending.Wait()
	}
}

func TestRDWSRejectsNonSSH(t *testing.T) {
	_, s := setupFlowStub(t)
	s.Kind = "http"
	s.sshClient = new(ssh.Client)
	rdPrepared.store(rdTargetOf(s), rdEnvInfo{})
	defer rdPrepared.take(rdTargetOf(s))
	w := httptest.NewRecorder()
	handleRDWS(w, httptest.NewRequest("GET", "/rd/ws?sid="+s.ID, nil))
	if w.Code != 400 {
		t.Fatalf("status=%d", w.Code)
	}
}
