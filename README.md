# 东光股份 · 宿舍管理系统

面向公司宿舍的住宿台账管理系统（基于开源租房管理框架二次开发）：以「房源 + 床位 + 住宿员工 + 成本」为主线，支持单台账、按项目绑定成员权限、月度人均住宿成本统计、批量导入与全盘备份。界面采用东光股份 logo 与品牌橙色，适配电脑端与手机端。

> 原租房场景的抄表、账单、收款、租客门户、自助申请、单据打印等入口已按公司宿舍口径隐藏（后端接口与数据表保留）。

## 主要功能

- **总览**：房源/床位/在住人数、在租月租金合计、人均住宿成本、租约到期提醒。
- **宿舍房源**：房源列表（公司 / 区域 / 项目筛选，新增编辑，Excel 导入导出）；页内「床位与费用」页签包含床位、费用项与按公司 / 区域 / 项目的拆分汇总。
- **项目维护（仅超级管理员）**：统一维护「项目 → 公司 / 区域」；为项目绑定成员并设置 **管理 / 编辑 / 只读** 权限；支持批量导入与模板下载。
- **住宿员工**：登记 / 编辑住户、退租结算（末表读数与单价联动、水/电/燃气单价可自定义）、同住成员、导出；受限成员只能看到授权项目的数据。
- **统计分析**：总览统计与宿舍汇总。
- **系统管理**：用户管理（新增 / 批量导入 / 启停 / 重置密码 / 后台权限）、系统配置、业务配置、备份管理（全盘备份、恢复、自动备份）、操作日志。
- **权限模型**：全公司共用一个「公司宿舍台账」；超级管理员在「项目维护」中把账号绑定到项目并设级别，实现按项目的数据隔离。
- **数据安全**：全盘备份包含 SQLite 整库快照与附件、合同、上传、导出四类文件，恢复前自动生成快照，失败自动回滚。

## 技术栈

- 后端：Go 1.26 / Gin / GORM / SQLite（CGO）
- 前端：Vue 3 / TypeScript / Vite / Pinia / Tailwind CSS
- 单进程同时提供 API 与前端静态资源，默认端口 `8910`

## 目录结构

```
server/        Go 后端（server/rental 为宿舍业务域）
web/           Vue 前端源码（构建产物 web/dist）
deploy/        docker compose 参考配置
docs/          文档，其中 DONGGUANG-二次开发说明.md 为完整改造记录
Dockerfile     多阶段容器构建
```

## 本地开发与构建

前端：

```bash
cd web
npm ci
npm run build        # 产物输出到 web/dist，运行目录里复制为 www/
```

后端（SQLite 需要开启 CGO）：

```bash
cd server
go build -trimpath -ldflags "-X smallgo/server/version.Version=0.18.2 \
  -X smallgo/server/version.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ) \
  -X smallgo/server/version.GitCommit=$(git rev-parse --short HEAD) \
  -X smallgo/server/version.AppName=rental" -o ../rental-dev .
```

> 构建时请带上真实版本号（不能为 `dev`），否则会被升级保护拦截。
> 交叉编译可借助 zig：Windows 设置 `CGO_ENABLED=1 CC="zig cc -target x86_64-windows-gnu"`；Linux 静态构建使用 `GOOS=linux GOARCH=amd64 CC="zig cc -target x86_64-linux-musl"` 并加 `-extldflags "-static"`。

## 运行与部署

运行目录需包含可执行文件（`rental` / `rental.exe`）、`www/`、`rental.config.json` 与 `data/`：

```bash
./rental start          # 后台启动（Windows：rental.exe start）
./rental status
./rental stop
# 或直接前台运行并显式指定目录：
./rental -data-dir ./data -web-dir ./www
```

- 默认监听 `127.0.0.1:8910`；公网部署建议放在 Nginx / Caddy 反向代理后并启用 HTTPS。
- Windows 桌面版可使用 `启动.bat` / `停止.bat`。
- 自行构建容器镜像：

```bash
docker build -t sushe .
docker run -d -p 8910:8910 -v ./data:/app/data sushe
```

## 初始使用

1. 全新空库首次启动会在 `/register` 引导创建管理员账号（首个账号即超级管理员）。
2. 登录后到「项目维护」新建项目并绑定负责成员；
3. 到「宿舍房源」新增房源（宿舍信息必填），再到「住宿员工」登记住户。
4. 数据目录 `data/` 包含数据库、上传文件、日志与备份，请整体备份；系统内「备份管理 → 全盘备份」可一键打包下载。

## 二次开发记录

详见 [docs/DONGGUANG-二次开发说明.md](docs/DONGGUANG-二次开发说明.md)。

## 许可证

MIT License，见 [LICENSE](LICENSE)。
