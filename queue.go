package queue

type Queue struct {
	url  []string
	head int
}

func (q *Queue) Enqueue(val string) {
	q.url = append(q.url, val)
}

func (q *Queue) Size() int {
	return len(q.url) - q.head
}

func (q *Queue) Pop() (string, bool) {
	if q.Size() == 0 {
		return "", false
	}
	item := q.url[q.head]
	q.head++
	return item, true
}
