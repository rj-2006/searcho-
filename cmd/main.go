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

type Visited struct {
	mu      sync.Mutex
	visited map[string]bool
}

// Claim marks url as visited and reports whether THIS call won the url
func (v *Visited) Claim(url string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.visited[url] {
		return false
	}
	v.visited[url] = true
	return true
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
					link.Fragment = ""
					urls = append(urls, link.String())
				}
			}
		}
	}
	return urls
}

// Worker Struct - the crawler minion
type Worker struct {
	client   *http.Client
	f        *Frontier
	v        *Visited
	depthMap *DepthMap
	pending  *Pending
	keywords []string
	mode     string
}

func (w *Worker) process(url string) {
	d := w.depthMap.Get(url)
	w.v.Claim(url)
	resp, err := w.client.Get(url)
	if err != nil {
		fmt.Println("fetch failed", err)
		return
	}
	body, _ := io.ReadAll(resp.Body)
	Defer(resp)
	links := extractLinks(body, url)
	for link := range links {
		if d+1 > maxdepth {
			continue
		} else if w.v.Claim(links[link]) {
			if !w.matches(links[link]) {
				continue
			}
			w.depthMap.Set(links[link], d+1)
			w.pending.Add()
			w.f.Enqueue(links[link])
		} else {
			continue
		}
	}
	fmt.Println("found :", len(links), "links: ")
	fmt.Print(links)
}

func (w *Worker) run(wg *sync.WaitGroup) {
	defer wg.Done()
	for {
		url, ok := w.f.pop()
		if ok {
			w.process(url)
			w.pending.Done()
			continue
		}
		if w.pending.IsZero() {
			break
		}
		time.Sleep(time.Millisecond)
	}
}

func (w *Worker) matchesAny(url string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(url, kw) {
			return true
		}
	}
	return false
}

func (w *Worker) matchesAll(url string, keywords []string) bool {
	for _, kw := range keywords {
		if !strings.Contains(url, kw) {
			return false
		}
	}
	return true
}

func (w *Worker) matches(url string) bool {
	if w.mode == "deep" {
		return w.matchesAll(url, w.keywords)
	}
	return w.matchesAny(url, w.keywords)
}

type Pending struct {
	mu    sync.Mutex
	count int
}

func (p *Pending) Add() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count++
}

func (p *Pending) Done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count--
}

func (p *Pending) IsZero() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return (p.count == 0)
}

type DepthMap struct {
	mu    sync.Mutex
	depth map[string]int
}

func (d *DepthMap) Get(url string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.depth[url]
}

func (d *DepthMap) Set(url string, depth int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.depth[url] = depth
}

var maxdepth int

var keywords = []string{"golang", "intern"}
var searchmode = "deep"

var wg sync.WaitGroup

func main() {
	f1 := Frontier{}
	p := Pending{}

	f1.Enqueue("https://www.reddit.com/r/golang/")
	p.Add()
	f1.Enqueue("https://www.reddit.com/r/cscareerquestions")
	p.Add()
	f1.Enqueue("https://news.ycombinator.com/")
	p.Add()
	f1.Enqueue("https://x.com/")
	p.Add()
	f1.Enqueue("https://stackoverflow.com/questions/tagged/golang")
	p.Add()
	f1.Enqueue("https://www.indiehackers.com/")
	p.Add()
	f1.Enqueue("https://lobste.rs/")
	p.Add()
	f1.Enqueue("https://github.com/search?q=golang+intern")
	p.Add()

	tr := &http.Transport{
		MaxIdleConns:       10,
		IdleConnTimeout:    30 * time.Second,
		DisableCompression: true,
	}

	client := &http.Client{Transport: tr}

	visited := &Visited{visited: make(map[string]bool)} // visited dedup, now thread-safe
	depthMap := &DepthMap{depth: make(map[string]int)}  // the depth map, now thread-safe
	maxdepth = 5

	worker := &Worker{client: client, f: &f1, v: visited, depthMap: depthMap, pending: &p, keywords: keywords, mode: searchmode}
	wg.Add(8)
	for i := 0; i < 8; i++ {
		go worker.run(&wg) // otherwise a deadlock might occur as if a simple wg is passed a copy of the waitgroup
		// is created which decrements but not the waitgroup in our main function it always remains at
		//  1 and hence the waitgroup never finishes
	}
	wg.Wait()
}
