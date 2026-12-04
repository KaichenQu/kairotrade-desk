# KairoTrade

[English](README.md)

KairoTrade 是市场研究工作台，提供交互式价格图表、研究对话、交易计划和私有交易日志。网页支持简体中文和英文，独立终端客户端支持 macOS 和 Linux。

## 快速启动

安装 Go 1.26 或更高版本和 Node 22。项目固定使用 Go 1.27.4 工具链，Go 会自动下载。在新克隆的仓库根目录运行以下命令。

```sh
npm ci
npm --prefix web ci
cp .env.example .env
sh scripts/go.sh build ./...
npm run dev
```

打开 <http://127.0.0.1:5174>。Go API 监听 <http://127.0.0.1:3000>。使用模板中的空配置时，需要外部账户或凭据的功能会显示为不可用。交易计划等本地功能可以直接在网页中体验。要用 Go 服务托管生产构建，运行 `npm run build` 和 `npm start`。

## 自托管

[环境变量模板](.env.example)列出了支持的设置。服务端凭据放在 API 主机上，前端构建变量放在构建环境中。

| 功能 | 设置 |
| --- | --- |
| 网页与 API 分开部署 | 在 API 主机设置 `PUBLIC_APP_URL`、`PUBLIC_API_URL` 和 `CORS_ORIGINS`，构建网页时设置 `VITE_API_BASE_URL`。 |
| 账户与数据库 | 设置 `SUPABASE_URL`、`SUPABASE_PUBLISHABLE_KEY`（或 `SUPABASE_ANON_KEY`）及仅供服务端使用的 `SUPABASE_SERVICE_ROLE_KEY`。对外提供服务前，按编号顺序应用 `supabase/migrations/` 下的全部迁移。新项目可以在安装 Docker 后导出 `SUPABASE_DB_URL`，再运行 `python3 scripts/migrate.py --from-version 1`。 |
| 研究与共享状态 | 设置 `DEEPSEEK_API_KEY` 以启用默认研究模型，设置 `REDIS_URL` 以启用共享缓存和协调。 |
| 盘中行情 | 将 `TV_SERVICE_URL` 指向你自己的行情服务，服务需实现[行情接口](docs/feed-interface.md)。 |
| 所有者功能与笔记同步 | 设置 `OWNER_USER_ID` 或 `OWNER_EMAIL`。配置 `R2_*` 凭据以存储笔记。若需要文件同步，将 `VAULT_DIR` 指向仓库外的私有目录。 |

将待同步的笔记放在 `VAULT_DIR` 下的 `Daily/Trades` 或 `Categories 分类/Quant` 中。设置 `OWNER_USER_ID` 后运行 `npm run notes:sync -- --dry-run`，可以预览导入结果。

[部署](docs/DEPLOY.md) · [终端客户端](docs/cli.md) · [贡献与测试](CONTRIBUTING.md) · [安全问题报告](SECURITY.md)

## 许可证

Copyright (C) 2026 KairoTrade contributors

KairoTrade 源代码采用 [GNU AGPL-3.0-only](LICENSE) 许可证。第三方组件沿用各自条款。详见[第三方许可声明](THIRD_PARTY_NOTICES.md)。
