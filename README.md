# WhatsApp Native untuk Arch Linux

Klien WhatsApp desktop native untuk Linux (Go + `whatsmeow` + Gio Wayland/X11), tanpa browser/Electron.

## Fitur
- **UI Native Linux (Wayland & X11)**: Dirender native dengan GPU (Gio UI), ringan, cepat dikompilasi, dan bertema gelap modern ala WhatsApp Desktop.
- **Protokol Langsung (`whatsmeow`)**: Hemat RAM, tanpa WebView/Chromium.
- **Login QR Code & Sesi Persisten**: Sesi dan riwayat chat disimpan lokal di `~/.local/share/whatsapp-arch/` menggunakan SQLite.
- **Notifikasi Desktop Native**: Menggunakan `notify-send` (`libnotify`).

## Cara Build & Install di Arch Linux

Pastikan dependensi dasar sudah terpasang:
```bash
sudo pacman -S --needed base-devel go wayland libxkbcommon libxkbcommon-x11 libx11 mesa vulkan-icd-loader sqlite libnotify
```

Lalu build dan install langsung dari direktori ini:
```bash
makepkg -si
```

Setelah terpasang, jalankan dari menu aplikasi (**WhatsApp Native**) atau terminal:
```bash
whatsapp-arch
```

## Build Manual (Linux Umum)
```bash
go build -o whatsapp-arch .
./whatsapp-arch
```
