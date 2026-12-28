# Transparent Device Manager

Render PostgreSQL をデータベースとして使用する、同意ベースの端末状態管理サーバーです。

## このサーバーが扱う情報

- 端末名、ランダムな端末ID
- アプリのバージョン
- 利用者が登録に同意したか
- 最終応答時刻（オンライン/オフライン判定）

**検索語句、閲覧履歴、ページ内容、ブラウザ通信内容は収集しません。**
端末登録は利用者の明示的な同意が必要です。管理画面から登録解除できます。

## Render へのデプロイ

1. この ZIP を展開して GitHub の新規リポジトリへ push。
2. Render で **New → Blueprint** を選び、そのリポジトリを接続。
3. `render.yaml` に従って Web Service と Render PostgreSQL が作成されます。
4. `ADMIN_PASSWORD` に12文字以上の強いパスワードを設定。
5. デプロイ完了後、Web Service の URL を開いて `admin` でログイン。

Render の PostgreSQL は Render が提供する `DATABASE_URL` を使用します。アプリ内に SQLite やローカルDBはありません。

## 手動で環境変数を設定する場合

- `DATABASE_URL`: Render PostgreSQL の Internal Database URL
- `ADMIN_PASSWORD`: 初回管理者パスワード（12文字以上）
- `COOKIE_SECURE`: 本番は `true`
- `PORT`: Render が自動設定。ローカル試験時は `8080`

管理者パスワードは初回起動時に Argon2id でハッシュ化してDBへ保存されます。後から `ADMIN_PASSWORD` を変更しても既存管理者パスワードは自動変更されません。

## 端末登録API

管理画面の「登録コードを発行」で30分有効・一回限りのコードを発行します。端末側の利用者に登録内容を説明し、同意を確認してから端末アプリが次を呼び出します。

`POST /api/enroll`

```json
{
  "code": "管理画面で発行した登録コード",
  "name": "利用者が識別できる端末名",
  "app_version": "1.0.0",
  "consent": true
}
```

成功時に `device_id` と `device_token` が返ります。端末トークンは端末側で安全に保管してください。管理画面には再表示されません。

### 状態通知

端末アプリは10分ごとなど、適切な間隔で次を送信します。

`POST /api/heartbeat`

Header: `Authorization: Bearer <device_token>`

```json
{"app_version":"1.0.0"}
```

このAPIは状態情報だけを更新します。遠隔コマンド実行機能やブラウザ監視機能はありません。

## WebSocket

管理画面は `/api/ws` に接続し、端末一覧の状態変化を受け取ります。これは端末のオンライン状態表示用であり、端末操作やブラウザ活動を配信するものではありません。

## セキュリティ上の注意

- `ADMIN_PASSWORD` は他サービスと使い回さないでください。
- Render の環境変数に秘密情報を保存し、GitHubへ `.env` や秘密情報を push しないでください。
- Render Free のDBプラン、保存期間、スリープ/容量条件は変更されることがあるため、デプロイ時に Render の最新仕様を確認してください。
- Free DB が期限切れになる可能性がある場合、必要なデータを定期的にバックアップしてください。
- このZIPには端末常駐エージェントは含まれていません。端末側は利用者に動作・登録状態が見え、共有停止ができる設計にしてください。

## ローカル起動（Go 1.23+）

```bash
export DATABASE_URL='postgres://...'
export ADMIN_PASSWORD='use-a-long-unique-password'
export COOKIE_SECURE=false
go mod tidy
go run .
```
