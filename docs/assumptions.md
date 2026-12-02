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
| Lisans | Henüz seçilmedi; depoda LICENSE dosyası yok. Temiz oda ilkesine uyuldu, hiçbir seçenek kapanmadı. | - |
| Yedek hedefi | Faz 6. | - |

## Faz 1'de bilerek ertelenenler

* **TOTP / 2FA, admin taklidi arayüzü, SFTP chroot, disk kotası:** Faz 5. Şemada
  `totp_secret` ve denetim kaydında `impersonator` alanları hazır.
* **İş ilerlemesinin SSE ile canlı akışı:** işler şimdilik eşzamanlı çalışıyor
  (kullanıcı oluşturma bir saniyenin altında); sonuç ve adımlar "İşler"
  ekranında. Uzun süren işler gelince (SSL, Faz 4) SSE eklenecek.
* **Kullanıcı askıya alma:** şemada `suspended` alanı var ve ajan askıdaki
  kullanıcının girişini reddediyor; arayüz düğmesi sonraki fazda.
* **package.update** her kullanıcının havuzunu yeniden yazar ama kullanıcı
  başına kilidi almaz, paket kilidini alır. Aynı anda aynı kullanıcı için
  başka bir iş çalışırsa sıralama garanti değil; Faz 2'de iş kuyruğuyla
  birleştirilecek.
