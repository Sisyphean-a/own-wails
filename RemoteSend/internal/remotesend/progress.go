package remotesend

import "math/big"

type TransferProgress struct {
	TotalFiles       int    `json:"totalFiles"`
	TotalDirectories int    `json:"totalDirectories"`
	ProcessedFiles   int    `json:"processedFiles"`
	SucceededFiles   int    `json:"succeededFiles"`
	FailedFiles      int    `json:"failedFiles"`
	TotalBytes       string `json:"totalBytes"`
	SentBytes        string `json:"sentBytes"`
}

func transferProgress(files []File) TransferProgress {
	p := TransferProgress{}
	total, sent := new(big.Int), new(big.Int)
	for _, f := range files {
		if f.IsDirectory {
			p.TotalDirectories++
			continue
		}
		p.TotalFiles++
		if f.State == "success" {
			p.SucceededFiles++
		}
		if f.State == "failed" || f.State == "not_sent" {
			p.FailedFiles++
		}
		if f.State == "success" || f.State == "skipped" || f.State == "failed" || f.State == "cancelled" || f.State == "not_sent" {
			p.ProcessedFiles++
		}
		size := new(big.Int)
		if f.SizeBytes != nil {
			size.SetString(*f.SizeBytes, 10)
		}
		total.Add(total, size)
		if f.State == "success" || f.State == "uploading" {
			amount, ok := new(big.Int).SetString(f.BytesSent, 10)
			if ok && amount.Sign() > 0 {
				if amount.Cmp(size) > 0 {
					amount.Set(size)
				}
				sent.Add(sent, amount)
			}
		}
	}
	p.TotalBytes = total.String()
	p.SentBytes = sent.String()
	return p
}
