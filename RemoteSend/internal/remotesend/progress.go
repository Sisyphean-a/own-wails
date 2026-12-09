package remotesend

import "math/big"

type TransferProgress struct {
	SucceededItems   int    `json:"succeededItems"`
	FailedItems      int    `json:"failedItems"`
	SkippedItems     int    `json:"skippedItems"`
	TotalFiles       int    `json:"totalFiles"`
	TotalDirectories int    `json:"totalDirectories"`
	ProcessedFiles   int    `json:"processedFiles"`
	SucceededFiles   int    `json:"succeededFiles"`
	FailedFiles      int    `json:"failedFiles"`
	TotalBytes       string `json:"totalBytes"`
	SentBytes        string `json:"sentBytes"`
}

// Rule: 总量允许超过 int64；只对发生变化的文件调整，不重复解析整个选区。
type progressTotals struct {
	counts TransferProgress
	total  big.Int
	sent   big.Int
	size   big.Int
	amount big.Int
}

func (p *progressTotals) add(f File, direction int) {
	if f.State == "success" {
		p.counts.SucceededItems += direction
	}
	if f.State == "failed" || f.State == "not_sent" {
		p.counts.FailedItems += direction
	}
	if f.State == "skipped" {
		p.counts.SkippedItems += direction
	}
	if f.IsDirectory {
		p.counts.TotalDirectories += direction
		return
	}
	p.counts.TotalFiles += direction
	if f.State == "success" {
		p.counts.SucceededFiles += direction
	}
	if f.State == "failed" || f.State == "not_sent" {
		p.counts.FailedFiles += direction
	}
	if f.State == "success" || f.State == "skipped" || f.State == "failed" || f.State == "cancelled" || f.State == "not_sent" {
		p.counts.ProcessedFiles += direction
	}
	p.size.SetInt64(0)
	if f.SizeBytes != nil {
		if _, ok := p.size.SetString(*f.SizeBytes, 10); !ok {
			p.size.SetInt64(0)
		}
	}
	p.amount.SetInt64(0)
	if f.State == "success" || f.State == "uploading" {
		if _, ok := p.amount.SetString(f.BytesSent, 10); !ok || p.amount.Sign() < 0 {
			p.amount.SetInt64(0)
		}
		if p.amount.Cmp(&p.size) > 0 {
			p.amount.Set(&p.size)
		}
	}
	if direction > 0 {
		p.total.Add(&p.total, &p.size)
		p.sent.Add(&p.sent, &p.amount)
	} else {
		p.total.Sub(&p.total, &p.size)
		p.sent.Sub(&p.sent, &p.amount)
	}
}

func (p *progressTotals) reset(files []File) {
	p.counts = TransferProgress{}
	p.total.SetInt64(0)
	p.sent.SetInt64(0)
	for _, f := range files {
		p.add(f, 1)
	}
}

func (p *progressTotals) snapshot() TransferProgress {
	result := p.counts
	result.TotalBytes = p.total.String()
	result.SentBytes = p.sent.String()
	return result
}

func transferProgress(files []File) TransferProgress {
	var p progressTotals
	p.reset(files)
	return p.snapshot()
}
