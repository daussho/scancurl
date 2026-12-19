# scancurl

Pemindai statis sederhana untuk installer shell. Butuh Go 1.23+ untuk
membangun CLI, dan `curl` di PATH untuk mengunduh skrip.

```bash
go build .
./scancurl -f https://zed.dev/install.sh   # tampilkan skrip jika pemeriksaan lolos
```

Untuk memindai tanpa menampilkan atau menjalankan isi skrip:

```fish
./scancurl --dry-run -fsSL https://bun.sh/install
```

Mode ini menampilkan hasil di stderr, tanpa prompt atau keluaran skrip.
Statusnya 0 jika lolos dan 1 jika ada temuan yang memblokir atau scan gagal.

Untuk meneruskan skrip ke shell, jalankan dari Bash:

```bash
set -o pipefail
./scancurl -f https://zed.dev/install.sh | sh
```

Untuk installer Bun yang memakai Bash:

```bash
./scancurl -fsSL https://bun.sh/install | bash
```

Secara default, parser mengikuti shebang `sh` atau `bash`, termasuk format
seperti `#!/usr/bin/env bash`. Tanpa shebang, parser memakai POSIX `sh`.
Gunakan `-shell bash` atau `-shell sh` untuk memilih parser secara manual.
Interpreter untuk eksekusi tetap ditentukan oleh perintah setelah pipe.

CLI menerima satu URL HTTPS. Flag `-f`, `-s`,
`-S`, dan `-L` boleh digabung, misalnya `-fsSL`. Perilaku keempat flag
selalu aktif, dengan pengalihan dibatasi ke HTTPS.

Pemeriksaan menandai pemanggilan literal `eval` dan pipeline langsung dari
`curl` atau `wget` ke shell. Panggilan langsung `rm`, `unlink`, `rmdir`, dan
`find -delete` juga ditandai. Pengecualian berlaku untuk satu target `rm`
berbentuk `-- "$variabel"` jika nilainya berasal langsung dari `mktemp` di
rangkaian perintah yang sama. Penulisan ulang variabel, target tambahan,
dan ekspansi seperti `"$variabel/.."` tetap memicu temuan. Ini heuristik
statis untuk pola yang dikenali. Khusus untuk `https://bun.sh/install`, pembersihan
ZIP dan direktori hasil ekstraksi diizinkan jika isi skrip cocok dengan hash
versi yang sudah diperiksa. Kalau skrip Bun berubah, aturan penghapusan biasa
berlaku lagi. Temuan mencantumkan nomor baris di stderr.
Jika ada temuan, CLI menanyakan konfirmasi lewat terminal. Jawab `y` atau
`yes` untuk melanjutkan. Enter, jawaban lain, atau proses tanpa terminal
menolak eksekusi. Jika ditolak atau unduhan atau parsing gagal, CLI keluar
dengan status 1 dan stdout kosong. Status 2 menandakan kesalahan penggunaan.
Skrip yang lolos atau disetujui dikirim dengan byte aslinya.

Aturan MVP hanya mencakup pola tersebut. Temuan bisa muncul pada installer
resmi. Skrip yang lolos masih bisa menjalankan tindakan berbahaya, misalnya
melalui perintah yang dirakit saat runtime atau file yang diunduh kemudian.

## Tes

Jalankan `go test -cover ./...`. Tes CLI menggunakan pengganti `curl` lokal
untuk simulasi unduhan. Tes tidak mengakses jaringan atau menjalankan skrip
installer.
