# HoskiaCP

Ubuntu 24.04 için web hosting kontrol paneli: nginx, PHP-FPM (8.3), her
kullanıcıya ayrı PHP-FPM havuzu. Go + SQLite + SvelteKit ile, sıfırdan
(temiz oda) yazılmıştır; HestiaCP'den kod veya şablon içermez.

## Durum

| Faz | Kapsam | Durum |
| --- | --- | --- |
| 0 · Temel | ajan iskeleti, soket + UID kontrolü, iş motoru, SQLite migration'ları, kurulum betiği, CI | bu dalda |
| 1 · Kullanıcılar ve giriş | paketler, kullanıcı oluşturma/silme, kullanıcı başına PHP havuzu, panel girişi ve oturum, admin arayüzü | bu dalda |
| 2 · Web siteleri | site, takma ad, nginx şablonları | sırada |

## Mimari

```
tarayıcı ──TLS──> nginx :8443 ──> hoskia-web (kullanıcı hoskia, root değil)
                                      │  JSON / Unix soketi
                                      ▼  /run/hoskia/agent.sock (root:hoskia 660)
                                 hoskia-agent (root) ──> useradd, /home, php-fpm havuzları
                                      │
                                 /var/lib/hoskia/state.db (root 600)
hoskia CLI (root) ────────────────────┘
```

* **hoskia-agent** sabit bir işlem listesi sunar (`user.create`,
  `package.update`, ...). Bağlanan sürecin UID'ini çekirdekten
  (`SO_PEERCRED`) okur; yalnız root ve `hoskia` kullanıcısını kabul eder.
  Komutlar her zaman argüman dizisiyle çalışır, kabuk kullanılmaz.
* **İş motoru:** her değiştirici işlem, `uygula` + `geri al` adımlarından
  oluşan bir iştir. Bir adım hata verirse tamamlanan adımlar ters sırayla
  geri alınır. İşler ve adımlar `jobs` / `job_steps` tablolarına yazılır;
  ajan yarıda kalırsa iş açılışta "yarıda kaldı" olarak işaretlenir.
* **Yetki iki yerde:** hoskia-web oturumdaki rolü kontrol eder, ajan aynı
  kontrolü aktör üzerinden tekrarlar.
* **hoskia-web** yalnız `/var/lib/hoskia/web/sessions.db` dosyasına yazar
  (systemd `ProtectSystem=strict`). Oturum çerezi HttpOnly + Secure +
  SameSite=Strict; değiştirici isteklerde `X-CSRF-Token`; 12 saat mutlak,
  1 saat boşta kalma süresi; 5 hatalı denemeden sonra IP ve kullanıcı
  başına katlanarak artan bekleme. CSP, satır içi betikleri SHA-256
  özetiyle izinler (`unsafe-inline` yok).
* Panel şifreleri Argon2id ile saklanır.

### Kullanıcı oluşturma adımları (`user.create`)

1. panel kaydını ekle (durum: hazırlanıyor)
2. `useradd` (kabuk paketten, varsayılan `/usr/sbin/nologin`)
3. ev dizini: `/home/<k>` 710 k:k, `web/` 751 root:k, `tmp/` 700 k:k
4. `hoskia-users` grubuna ekle
5. `/etc/php/8.3/fpm/pool.d/hoskia-<k>.conf` (soket `/run/php/hoskia-<k>.sock`, k:www-data 660, `open_basedir`)
6. `php-fpm8.3 -t`, sonra reload; test başarısızsa her şey geri alınır
7. durum: aktif + denetim kaydı

## Geliştirme

Gereken: Go 1.24+, Node 22.

```sh
make ui        # SvelteKit arayüzünü derler, internal/webui/dist'e yazar
make build     # bin/hoskia, bin/hoskia-agent, bin/hoskia-web (statik, CGO yok)
make test
```

Sisteme dokunmadan yerelde denemek için (root olmayan kullanıcıyla):

```sh
make dev-agent                     # 1. terminal: bellek içi sahte sistem
make dev-web                       # 2. terminal: http://127.0.0.1:8083
echo 'GucluSifre123' | bin/hoskia --socket .dev/agent.sock admin create --email you@example.com --password-stdin
```

Arayüzü sıcak yeniden yüklemeyle geliştirmek için `cd web && npm run dev`
(API isteklerini 127.0.0.1:8083'e yönlendirir).

## Kurulum (temiz Ubuntu 24.04)

```sh
make all
sudo ./packaging/install.sh
```

Betik nginx ve php8.3-fpm'i kurar, `hoskia` sistem kullanıcısını açar,
kendinden imzalı bir panel sertifikası üretir, systemd servislerini başlatır
ve ilk yöneticiyi sorar. Panel: `https://SUNUCU_IP:8443`.

## CLI

```sh
hoskia user list
hoskia user create --name ali --email ali@example.com --package default
hoskia package update --name default --php-children 10
hoskia job list
hoskia job get 12
hoskia audit
```

## Varsayımlar

Tasarım dokümanındaki açık sorular için kullanılan varsayılanlar
[docs/assumptions.md](docs/assumptions.md) dosyasında.
