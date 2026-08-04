package main

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

type Frontier struct {
	items []string
	head  int
}

func (f *Frontier) Enqueue(url string) {
	f.items = append(f.items, url)
}

func (f *Frontier) Size() int {
	return len(f.items) - f.head
}

func (f *Frontier) pop() (string, bool) {
	if f.Size() == 0 {
		return "", false
	}
	item := f.items[f.head]
	f.head++
	return item, true
}

func Defer(resp *http.Response) {
	defer resp.Body.Close()
}

func main() {
	f1 := Frontier{}

	f1.Enqueue("https://google.com")
	f1.Enqueue("https://reddit.com")
	f1.Enqueue("https://x.com")
	f1.Enqueue("https://news.ycombinator.com")

	tr := &http.Transport{
		MaxIdleConns:       10,
		IdleConnTimeout:    30 * time.Second,
		DisableCompression: true,
	}

	client := &http.Client{Transport: tr}

	for {
		url, ok := f1.pop()
		if !ok {
			break
		}
		resp, err := client.Get(url)
		if err != nil {
			fmt.Println("fetch failed:", err)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		Defer(resp)
		fmt.Println(resp.StatusCode)
		if len(body) > 500 {
			fmt.Println(string(body[:500]))
		}
	}

}
