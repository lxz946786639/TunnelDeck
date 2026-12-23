package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/big"
	"strings"
	"sync"
	"time"
)

const captchaTTL = 5 * time.Minute

type Captcha struct {
	ID    string `json:"captcha_id"`
	Image string `json:"image"`
}

type captchaEntry struct {
	answer    string
	expiresAt time.Time
}

type CaptchaStore struct {
	mu      sync.Mutex
	entries map[string]captchaEntry
}

func NewCaptchaStore() *CaptchaStore {
	return &CaptchaStore{entries: make(map[string]captchaEntry)}
}

var digitGlyphs = [10][7]string{
	{"01110", "10001", "10011", "10101", "11001", "10001", "01110"},
	{"00100", "01100", "00100", "00100", "00100", "00100", "01110"},
	{"01110", "10001", "00001", "00010", "00100", "01000", "11111"},
	{"11110", "00001", "00001", "01110", "00001", "00001", "11110"},
	{"00010", "00110", "01010", "10010", "11111", "00010", "00010"},
	{"11111", "10000", "10000", "11110", "00001", "00001", "11110"},
	{"01110", "10000", "10000", "11110", "10001", "10001", "01110"},
	{"11111", "00001", "00010", "00100", "01000", "01000", "01000"},
	{"01110", "10001", "10001", "01110", "10001", "10001", "01110"},
	{"01110", "10001", "10001", "01111", "00001", "00001", "01110"},
}

func randomInt(max int) (int, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0, err
	}
	return int(n.Int64()), nil
}

func (c *CaptchaStore) Create(now time.Time) (Captcha, error) {
	if c == nil {
		return Captcha{}, fmt.Errorf("captcha unavailable")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Captcha{}, err
	}
	id := fmt.Sprintf("%x", raw)
	answerBytes := make([]byte, 5)
	for i := range answerBytes {
		n, err := randomInt(10)
		if err != nil {
			return Captcha{}, err
		}
		answerBytes[i] = byte('0' + n)
	}
	answer := string(answerBytes)
	img := image.NewRGBA(image.Rect(0, 0, 148, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 148; x++ {
			v, _ := randomInt(18)
			img.SetRGBA(x, y, color.RGBA{uint8(238 + v), uint8(242 + v/3), uint8(250), 255})
		}
	}
	for i := 0; i < 7; i++ {
		x1, _ := randomInt(148)
		y1, _ := randomInt(48)
		x2, _ := randomInt(148)
		y2, _ := randomInt(48)
		c := color.RGBA{uint8(140 + i*12), uint8(165 + i*8), uint8(215), 255}
		drawLine := func(ax, ay, bx, by int) {
			dx, dy := bx-ax, by-ay
			steps := maxAbs(dx, dy)
			if steps == 0 {
				return
			}
			for s := 0; s <= steps; s++ {
				x := ax + dx*s/steps
				y := ay + dy*s/steps
				if x >= 0 && x < 148 && y >= 0 && y < 48 {
					img.SetRGBA(x, y, c)
				}
			}
		}
		drawLine(x1, y1, x2, y2)
	}
	for i := 0; i < 5; i++ {
		digit := int(answer[i] - '0')
		ox := 12 + i*26
		oy := 6
		jitter, _ := randomInt(6)
		oy += jitter - 3
		shade, _ := randomInt(65)
		fg := color.RGBA{uint8(20 + shade), uint8(45 + shade), uint8(95 + shade), 255}
		for row, bits := range digitGlyphs[digit] {
			for col, ch := range bits {
				if ch != '1' {
					continue
				}
				for dy := 0; dy < 4; dy++ {
					for dx := 0; dx < 4; dx++ {
						x, y := ox+col*4+dx, oy+row*4+dy
						if x >= 0 && x < 148 && y >= 0 && y < 48 {
							img.SetRGBA(x, y, fg)
						}
					}
				}
			}
		}
	}
	for i := 0; i < 100; i++ {
		x, _ := randomInt(148)
		y, _ := randomInt(48)
		v, _ := randomInt(120)
		img.SetRGBA(x, y, color.RGBA{uint8(100 + v), uint8(110 + v/2), uint8(150), 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Captcha{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, entry := range c.entries {
		if now.After(entry.expiresAt) {
			delete(c.entries, key)
		}
	}
	if len(c.entries) >= 5000 {
		return Captcha{}, fmt.Errorf("captcha capacity exceeded")
	}
	c.entries[id] = captchaEntry{answer: answer, expiresAt: now.Add(captchaTTL)}
	return Captcha{ID: id, Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func maxAbs(a, b int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	if a > b {
		return a
	}
	return b
}

func (c *CaptchaStore) Verify(id, answer string, now time.Time) bool {
	id = strings.TrimSpace(id)
	answer = strings.TrimSpace(answer)
	if c == nil || id == "" || answer == "" {
		return false
	}
	c.mu.Lock()
	entry, ok := c.entries[id]
	if ok {
		delete(c.entries, id)
	}
	c.mu.Unlock()
	if !ok || now.After(entry.expiresAt) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(entry.answer), []byte(answer)) == 1
}
