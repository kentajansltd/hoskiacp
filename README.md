# HoskiaCP

Ubuntu 24.04 için web hosting kontrol paneli: nginx, PHP-FPM (8.3), her
kullanıcıya ayrı PHP-FPM havuzu. Go + SQLite + SvelteKit ile, sıfırdan
(temiz oda) yazılmıştır; HestiaCP'den kod veya şablon içermez.

## Durum

| Faz | Kapsam | Durum |
| --- | --- | --- |
| 0 · Temel | ajan iskeleti, soket + UID kontrolü, iş motoru, SQLite migration'ları, kurulum betiği, CI | bu dalda |
| 1 · Kullanıcılar ve giriş | paketler, kullanıcı oluşturma/silme, kullanıcı başına PHP havuzu, panel girişi ve oturum, admin arayüzü | bu dalda |
| 2 · Web siteleri | site oluşturma/silme, takma adlar, nginx şablonları, toplu reload kuyruğu, Siteler ekranı | bu dalda |
| 3 · Veritabanları | MariaDB veritabanı ve kullanıcıları | sırada |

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

### Site oluşturma adımları (`site.create`)

Yeni site için yeni PHP havuzu açılmaz; vhost kullanıcının mevcut
`/run/php/hoskia-<k>.sock` soketine yönlenir ve yalnız nginx yeniden yüklenir.

1. alan adını doğrula: küçük harf, IDN ise punycode, çıplak IP ve joker yok;
   ad ve takma adlar sunucu genelinde benzersiz (site ve takma ad tabloları
   birlikte); ana alan adı başka kullanıcıdaysa alt alan adı reddedilir;
   paket sınırları (site sayısı, site başına takma ad) kayıtla aynı
   veritabanı işleminde kontrol edilir. `www.<alan>` otomatik eklenir
   (`no_www` ile kapatılır, paket sınırı doluysa atlanır).
2. log dosyaları: `/var/log/nginx/hoskia/<alan>.{access,error}.log` root:k 640
3. dizinler (her yol `/`'dan `O_NOFOLLOW` ile tek tek açılır; yolda sembolik
   bağ varsa iş durur):
   * `/home/<k>` üzerine `www-data` için yalnız geçiş (`--x`) ACL'i
   * `~/web/<alan>` root:k 751 (kullanıcı `public_html`'i başka bir şeyle değiştiremez)
   * `public_html` k:www-data 750 (karşılama sayfası root tarafından,
     dizin kullanıcıya verilmeden önce yazılır)
   * `private` k:k 700, `logs` root:k 750 (log dosyalarına bağlantılar; okunur, silinemez)
4. vhost: `/etc/nginx/hoskia/sites/<alan>.conf` (root 644)
5. `nginx -t`; başarısızsa her şey geri alınır, reload yapılmaz
6. durum: aktif; reload kuyruğa yazılır

Vhost'ta `disable_symlinks if_not_owner` vardır: bir kullanıcı başka
kullanıcının dosyasına bağlantı koysa bile nginx onu sunmaz. Gizli dosyalar
(`.env`, `.git`) 404 döner; `/.well-known/acme-challenge/` Faz 4 için ortak
`/var/lib/hoskia/acme-webroot` dizinine bakar.

**Reload kuyruğu:** nginx yapılandırmasına dokunan her iş global `nginx`
kilidini alır ve `nginx -t`'yi kendisi çalıştırır (geri alma bu yüzden doğru
çalışır). Yalnız reload kuyruğa yazılır: 500 ms içinde gelen istekler tek bir
reload'da birleşir (en çok 5 sn bekler). Ajan dururken bekleyen reload yapılır.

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
hoskia site create --user ali --domain örnek.com.tr --alias ornek.net
hoskia site list --user ali
hoskia site alias add ornek.com.tr ornek.org
hoskia site delete ornek.com.tr
hoskia user create --name ali --email ali@example.com --package default
hoskia package update --name default --php-children 10
hoskia job list
hoskia job get 12
hoskia audit
```

## Varsayımlar

Tasarım dokümanındaki açık sorular için kullanılan varsayılanlar
[docs/assumptions.md](docs/assumptions.md) dosyasında.
