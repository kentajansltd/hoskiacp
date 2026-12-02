# Açık sorular için kullanılan varsayılanlar

Mimari dokümanındaki açık sorular henüz yanıtlanmadı. Faz 0-1 kodu aşağıdaki
varsayımlarla yazıldı; herhangi biri değişirse ilgili yer belirtildi.

| Soru | Varsayım | Kodu etkileyen yer |
| --- | --- | --- |
| Panel şifresi SFTP'den ayrı mı? | Ayrı. Panel şifresi Argon2id ile `users.password_hash`'te; Linux kullanıcısının şifresi hiç ayarlanmıyor (SFTP Faz 5). | `internal/agent/ops/users.go` |
| Panel portu | 8443 | `packaging/nginx/panel.conf`, `hoskia.toml` |
| Bayi rolü | Faz 6. Şemada `role` yalnız `admin` / `user`. | `internal/store/migrations/0001_init.sql` |
| Kullanıcı başına farklı PHP sürümü | Yok: kullanıcı başına tek havuz, PHP 8.3. `php_pools.user_id` benzersiz. | `ops.Config.PHPVersion` |
| DNS ve e-posta | Bu sürümde yok. | - |
| Lisans | GPLv3 (depodaki `LICENSE`, depo sahibi ekledi). Kod temiz oda ilkesiyle yazıldı. | `LICENSE` |
| Yedek hedefi | Faz 6. | - |

## Faz 1'de bilerek ertelenenler

* **TOTP / 2FA, admin taklidi arayüzü, SFTP chroot, disk kotası:** Faz 5. Şemada
  `totp_secret` ve denetim kaydında `impersonator` alanları hazır.
* **İş ilerlemesinin SSE ile canlı akışı:** işler şimdilik eşzamanlı çalışıyor
  (kullanıcı oluşturma bir saniyenin altında); sonuç ve adımlar "İşler"
  ekranında. Uzun süren işler gelince (SSL, Faz 4) SSE eklenecek.
* **Kullanıcı askıya alma:** şemada `suspended` alanı var ve ajan askıdaki
  kullanıcının girişini reddediyor; arayüz düğmesi sonraki fazda.
* ~~package.update kullanıcı başına kilidi almıyor~~: Faz 2'de iş motoru
  birden çok kilit anahtarı aldı (sıralı, kilitlenme olmaz); package.update
  artık etkilediği her kullanıcının kilidini de tutuyor.

## Faz 2 varsayımları

| Konu | Varsayım | Kodu etkileyen yer |
| --- | --- | --- |
| Takma ad sınırı | `max_aliases` **site başına** (HestiaCP'deki gibi), kullanıcı toplamı değil. Otomatik `www.` de sayılır; yer yoksa eklenmez. | `store.InsertSite`, `ops.opSiteCreate` |
| Site dizininin sahibi | `~/web/<alan>` root:k 751; kullanıcı yalnız `public_html` ve `private` içine yazar. HestiaCP'de bu dizin kullanıcınındır; burada root bıraktık ki kullanıcı `public_html`'i sembolik bağla değiştiremesin. | `ops/sites.go` |
| Dizin seti | `public_html`, `private`, `logs`. `cgi-bin`, `document_errors`, `stats` yok. | `ops/sites.go` |
| Site silme | Dosyalar da silinir (geri dönüş yok; arayüz ayrıca onay ister). Yedek Faz 6. | `opSiteDelete` |
| IP | Tüm siteler `*:80` (ve açıksa `[::]:80`) dinler; site başına IP şemada var, arayüzü yok. `listen_ipv6 = false` IPv6'sı kapalı çekirdekler için. | `hoskia.toml`, vhost şablonu |
| Kullanıcıya özel nginx ayarı ve "varsa dahil et" parçaları | Yok. HTTPS/HSTS parçaları Faz 4'te vhost yeniden üretilerek eklenecek. | vhost şablonu |
| Joker alan adı (`*.ornek.com`) | Reddedilir (DNS-01 gerektirir). | `validate.Domain` |
| Varsayılan sunucu | Bilinmeyen Host başlığına nginx 444 döner; kurulum Ubuntu'nun `sites-enabled/default` bağını kaldırır. | `packaging/nginx/hoskia.conf`, `install.sh` |
| Log döndürme | `/etc/logrotate.d/hoskia-nginx`, haftalık, 8 kopya, `copytruncate` (sahiplik root:k korunur). | `packaging/logrotate` |

## Faz 2'de bilerek ertelenenler

* **Site askıya alma** (şemada `suspended` var), **site başına IP** ve
  **site başına PHP sürümü** arayüzü.
* **Disk kullanımı** gösterimi (Faz 5, kota ile birlikte).
* **Reload hatası bildirimi:** kuyruktaki reload `nginx -t`'den geçmiş bir
  yapılandırmayı yükler; yine de başarısız olursa (nginx durmuşsa) yalnız
  ajan günlüğüne yazılıyor, arayüzde görünmüyor.
* package.update, kullanıcı listesini kilitleri almadan önce okur; tam o
  anda aynı pakete yeni kullanıcı açılırsa o kullanıcının havuzu eski
  değerle kalabilir (bir sonraki paket değişikliğinde düzelir).
