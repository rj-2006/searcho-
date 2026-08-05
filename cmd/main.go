package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"net/url"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type Frontier struct {
	mu    sync.Mutex
	items []string
	head  int
}

func (f *Frontier) Enqueue(url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items = append(f.items, url)
}

func (f *Frontier) Size() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items) - f.head
}

func (f *Frontier) pop() (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock() // whenever using defer mu.Unlock() it only executes after the function exits
	if (len(f.items) - f.head) == 0 {
		return "", false
	}
	item := f.items[f.head]
	f.head++
	return item, true
}

func Defer(resp *http.Response) {
	defer resp.Body.Close()
}

// function that extracts href links from our document body that we are fetching
func extractLinks(body []byte, pageUrl string) []string {
	var urls []string
	base, err := url.Parse(pageUrl)
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		fmt.Println("error parsing the html: ", err)
	}
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.DataAtom == atom.A {
			for _, a := range n.Attr {
				if a.Key == "href" {
					link, err := base.Parse(a.Val) // link is a url object check the docs for the structure
					if err != nil {
						log.Fatal(err)
					}
					urls = append(urls, link.String())
				}
			}
		}
	}
	return urls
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

	visited := make(map[string]bool)

	for {
		url, ok := f1.pop()
		visited[url] = true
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
		links := extractLinks(body, url)
		for link := range links {
			if visited[links[link]] {
				continue
			} else {
				visited[links[link]] = true
				f1.Enqueue(links[link])
			}
		}
		fmt.Println("found :", len(links), "links: ")
		fmt.Print(links)
	}
}
