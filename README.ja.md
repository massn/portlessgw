# Portless Gateway

[English](README.md)

**Portless + Tailscale で、開発マシンのローカルアプリを、tailnet 内のスマートフォンや別の PC からひとつの HTTPS URL で開けます。**

Portless はアプリに `demo.localhost` のような名前を付け、割り当てたポートを管理します。Portless Gateway はその登録情報を自動で読み取り、ダッシュボードにアプリを一覧表示します。Tailscale Serve は、開発マシンの tailnet アドレスでダッシュボードと各アプリへのアクセスを提供します。アクセスできる端末やユーザーは tailnet のポリシーで決まります。

| アクセス先 | 例 |
| --- | --- |
| 開発マシン上の Portless アプリ | `demo.localhost` |
| tailnet から開くダッシュボード | `https://devbox.example.ts.net/` |
| tailnet から同じアプリを直接開く URL | `https://devbox.example.ts.net/demo/` |

```mermaid
flowchart LR
    Device["tailnet 内のスマートフォンや PC"] -->|HTTPS| Serve["Tailscale Serve"]
    subgraph Dev["開発マシン"]
        Serve --> Gateway["Portless Gateway · / にアプリ一覧"]
        Gateway -->|/demo/| App["デモアプリ · ローカルの HTTP ポート"]
        Portless["Portless · ローカルルートの管理"] -.->|アプリ名とポート| Gateway
    end
```

Portless Gateway は独立したプロジェクトです。

## Quick Start

開発マシンに Go 1.24 以上、Portless 0.19 と Node.js 24 以上、Tailscale 1.80 以上の CLI を用意します。対応環境は macOS と Linux の amd64・arm64 です。開発マシンとアクセス元の端末を同じ tailnet に接続し、tailnet の DNS 設定で HTTPS 証明書を有効にしてください。[Tailscale Serve のセットアップ](https://tailscale.com/docs/features/tailscale-serve)

1. ゲートウェイをビルドします。

   ```sh
   git clone https://github.com/massn/portlessgw.git
   cd portlessgw
   go build -o ./portless-gateway ./cmd/portless-gateway
   ```

2. Portless でアプリを起動します。動作確認には次のデモを使えます。このターミナルは起動したままにします。

   ```sh
   portless run --name demo --no-worktree node -e '
     require("node:http")
       .createServer((req, res) => res.end("Hello from Portless!"))
       .listen(Number(process.env.PORT), "127.0.0.1")
   '
   ```

3. 別のターミナルで `portlessgw` ディレクトリに移動し、ゲートウェイを起動します。

   ```sh
   ./portless-gateway up
   ```

4. tailnet に接続した別の端末で、`up` が表示した HTTPS URL を開き、一覧から **demo** を選びます。URL の末尾に `demo/` を足すと、アプリを直接開けます。

Tailscale Serve の有効化 URL が表示された場合は、そのページで設定を済ませてから `up` を再実行します。ゲートウェイを Ctrl+C で止めると、ゲートウェイが作成した Serve のルート設定も解除されます。使用する HTTPS ポートに既存のルート設定がある場合、`up` はそこで停止します。

## ダッシュボード

登録済みアプリと各ポートの接続状態を自動更新します。スマートフォン表示、キーボード操作、ライト・ダークテーマに対応しています。

![ダッシュボードの表示例](docs/screenshots/light-1280.png)

[ダークテーマ](docs/screenshots/dark-1280.png) · [スマートフォン表示](docs/screenshots/light-375.png)

## コマンド

| コマンド | 用途 |
| --- | --- |
| `serve` | 開発マシン上の `http://127.0.0.1:7777/` で確認します。 |
| `status` | ゲートウェイの稼働状況と Serve の公開状態を確認します。 |
| `doctor` | Portless、Tailscale、HTTPS の利用可否、待ち受けポートを確認します。 |
| `down` | 異常終了後などに、記録された Serve の公開設定を解除します。 |
| `service install` / `service uninstall` | launchd または systemd のユーザーサービスを管理します。 |

設定はフラグ、`PGW_*` 環境変数、`${XDG_CONFIG_HOME:-$HOME/.config}/portless-gateway/config.toml` の順に優先されます。[設定ファイルの例](README.md#configuration)

## 制限

- 対象は、開発マシンの IPv4 ループバックで HTTP を受ける、登録済みの `.localhost` ルートです。
- アプリ内で絶対パスに遷移すると、URL からアプリ名が外れることがあります。その場合、同一オリジンの Referer、次にブラウザで最後に選んだアプリを使って転送先を判断します。リンクを共有するときは、パスにアプリ名を含めてください。
- すべてのアプリが同じブラウザオリジンを使うため、ストレージや Service Worker のスコープが重なる場合があります。同じゲートウェイには、互いに信頼できるアプリを置いてください。
- 登録時刻がないルートには、ポートと状態が表示されます。
