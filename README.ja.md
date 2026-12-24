# Portless Gateway

[English](README.md)

同じマシンで動く Portless アプリを一覧にまとめ、tailnet 内から `/<アプリ名>/` で開けるようにします。Portless および Tailscale の公式プロジェクトとは独立しています。

## 起動

```sh
npm install -g portless@0.19.0
go install github.com/massn/portlessgw/cmd/portless-gateway@latest
portless-gateway up
```

Portless 0.19 には Node.js 24 以上が必要です。ソースからビルドする場合は Go 1.24 以上で `go build ./cmd/portless-gateway` を実行します。対象は macOS と Linux の amd64、arm64 です。

Tailscale 1.80 以上を使用し、管理画面の DNS 設定で HTTPS 証明書を有効にします。起動時のログに表示された URL を開いてください。有効化 URL が表示された場合はそのページで設定し、`up` を再実行します。Ctrl+C で終了すると、ゲートウェイが作った Serve のルート設定を解除します。既存のルート設定がある場合は公開を中止します。[Tailscale Serve の公式手順](https://tailscale.com/docs/features/tailscale-serve)

`portless-gateway serve` でローカルの `http://127.0.0.1:7777/` に起動します。`status` は稼働状況、`doctor` は依存コマンド・HTTPS・待ち受けポートを確認します。`down` は記録された公開設定を解除します。`service install` と `service uninstall` でユーザーの常駐サービスを管理できます。

設定はフラグ、`PGW_*` 環境変数、`config.toml` の順で優先します。設定ファイルの例は [英語版 README](README.md) にあります。

## 制限

絶対パスへの遷移ではアプリ名の接頭辞が外れる場合があります。そのときは同一オリジンの Referer、次にブラウザで最後に選んだアプリの Cookie を使います。接頭辞のない URL を共有すると別のアプリに届くことがあります。すべてのアプリがオリジンを共有するため、ブラウザのストレージや Service Worker が干渉する可能性があります。同居させるアプリは相互に信頼できるものに限ってください。対象は同じマシンの IPv4 ループバックで HTTP を受ける `.localhost` ルートです。
