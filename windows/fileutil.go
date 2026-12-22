package main

import "os"

// 先寫暫存檔再改名：寫到一半當機、斷電時，原本的檔案還是完整的。同一個檔案不要兩個 goroutine 同時寫（暫存檔同名）
func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
