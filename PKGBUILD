# Maintainer: Antigravity <antigravity@localhost>
pkgname=whatsapp-arch
pkgver=0.1.0
pkgrel=1
pkgdesc="Native WhatsApp desktop client for Arch Linux (Go + whatsmeow + Gio Wayland/X11)"
arch=('x86_64' 'aarch64')
url="https://github.com/antigravity/whatsapp-arch"
license=('MIT')
depends=('wayland' 'libxkbcommon' 'libxkbcommon-x11' 'libx11' 'mesa' 'vulkan-icd-loader' 'sqlite' 'libnotify')
makedepends=('go')
source=()
sha256sums=()

build() {
  cd "${startdir}"
  export CGO_ENABLED=1
  export CGO_CPPFLAGS="${CPPFLAGS}"
  export CGO_CFLAGS="${CFLAGS}"
  export CGO_CXXFLAGS="${CXXFLAGS}"
  export CGO_LDFLAGS="${LDFLAGS}"
  export GOFLAGS="-buildmode=pie -trimpath -mod=readonly -modcacherw"

  go build -o "${srcdir}/${pkgname}" .
}

package() {
  install -Dm755 "${srcdir}/${pkgname}" "${pkgdir}/usr/bin/${pkgname}"
  install -Dm644 "${startdir}/packaging/id.antigravity.WhatsAppArch.desktop" \
    "${pkgdir}/usr/share/applications/id.antigravity.WhatsAppArch.desktop"
  install -Dm644 "${startdir}/packaging/id.antigravity.WhatsAppArch.svg" \
    "${pkgdir}/usr/share/icons/hicolor/scalable/apps/id.antigravity.WhatsAppArch.svg"
}
