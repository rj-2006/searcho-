package main

import "fmt"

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

func main() {
	f1 := Frontier{}

	f1.Enqueue("www.google.com")
	f1.Enqueue("www.reddit.com")
	f1.Enqueue("www.x.com")

	for {
		url, ok := f1.pop()
		if !ok {
			break
		}
		fmt.Println(url)
	}
}
