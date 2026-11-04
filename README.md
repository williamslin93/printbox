# PrintBox

面向 **ARM 边缘设备 + 轻量 Docker** 的自助打印服务，基于 Gin 提供标准打印路由，可在局域网、云端（外网）使用，支持取件码自助打印。

- 镜像体积：**约 12MB**（scratch + 静态二进制）
- 运行内存：< 50MB
- 交叉编译：零 CGO，纯 Go SQLite（`modernc.org/sqlite`）

---

## 一、已实现功能

| 模块 | 说明 | 对应接口 |
|---|---|---|
| **接口打印** | 静默批量打印，标准 JSON 协议 | `POST /print`、`POST /getPrinter` |
| **本机打印** | 网页上传 PDF/图片直接打印，图片自动转 PDF | 管理面板 |
| **打印机自动发现** | mDNS 自动发现局域网 IPP/AirPrint 打印机，无需手填 IP | `GET /api/discover` |
| **打印机管理** | 打印机列表 / 手动添加 / 启用禁用 / 删除 / 备注 | `GET/POST/DELETE /api/printers` |
| **上传取件** | 上传文件 → 生成 6 位取件码 → 凭码打印 | `POST /upload/single`、`POST /upload/checkPin`、`POST /api/pickup` |
| **自助打印二维码** | 一键生成顾客扫码打印页二维码，可下载张贴 | `GET /api/qr` |
| **隔空打印** | 局域网 H5 分享（口令/限次/限时） | `POST /air/*` |
| **打印日志** | 全部任务/订单记录 | `GET /api/orders` |
| **记账对账** | 收款码 + 金额 + 实付金额确认 + 统计 + CSV 导出 | `GET /api/summary`、`/api/billing`、`POST /api/pay/confirm` |
| **账户管理** | 后台密码 / 外网接口 secret_key 查看与重置 | `GET /api/account`、`POST /api/account/*` |
| **文档存储** | 上传文件占用统计 / 列表 / 删除 / 一键清空 | `GET /api/storage`、`POST /api/storage/cleanup` |
| **设备管理** | 局域网设备记录 / 禁止 / 激活 | `GET /api/devices` |
| **图像转 PDF** | 纯 Go 手写 PDF，JPEG/PNG/GIF | `POST /upload/convert` |
| **Office 转 PDF** | Word/Excel/PPT 等自动转 PDF 打印（需 `printbox:full` 镜像） | 上传/取件/接口打印链路自动识别 |
| **模板打印** | 模板卡片列表 + 全屏拖拽设计器 + 打印数据表格；支持 CSV 导入、批量套打、模板导入导出 | `GET/POST /api/templates`、`/api/templates/import|export`、`/api/template-records/*` |
| **加急单** | 顾客勾选加急（不产生任何加价），后台顶部提醒条 + 声音提示，标记已读 | `GET /api/queue/urgent`、`POST /api/queue/urgent/ack` |
| **外观偏好持久化** | 主题色 / 语言 / 字号 / 深浅模式存后端，换浏览器、多端保持一致 | `GET/POST /api/appearance`、`POST /api/theme` |

> 未实现（依赖 Windows / 第三方云）：虚拟打印机客户端、Office/WPS 原生解析排版、云外网接口、微信支付、小程序端。

---

## 二、快速开始

### 方式 A：导入预构建镜像（最快，无需编译）

已提供 arm64 镜像包 `printbox-0.1.5-arm64.tar`（内含 `latest` 标签），直接导入：

```bash
# 1. 把 tar 包传到目标设备任意目录
docker load -i printbox-0.1.5-arm64.tar

# 2. 启动（auto 引擎自动发现打印机，无需填 IP）
docker run -d --name printbox \
  --network host \
  -v /data/printbox-data:/data \
  -e OP_PRINTER_ENGINE=auto \
  -e OP_PRINTER_NAME=PrintBox \
  --restart unless-stopped \
  printbox:latest

# 3. 访问 http://设备IP:10081
```

### 方式 B：docker compose（本地构建）

```bash
# 1. 上传本项目到目标设备（如 /data/printbox）
cd /data/printbox

# 2. 编辑 docker-compose.yml，改打印机 IP
#    OP_PRINTER_ENGINE=raw  （网络打印机走 TCP 9100）
#    OP_PRINTER_RAW_HOST=你的打印机IP

# 3. 启动
docker compose up -d

# 4. 访问管理面板
#    http://设备IP:10081
```

### 方式 C：直接跑二进制

```bash
make build-arm64                 # 产出 bin/printbox-arm64
./bin/printbox-arm64 -config config.yml
```

---

## 三、打印后端（六种引擎）

在 `docker-compose.yml` 的 `OP_PRINTER_ENGINE` 或 `config.yml` 的 `printer.engine` 切换：

| 引擎 | 适用场景 | 说明 |
|---|---|---|
| `auto` | **自动发现（推荐）** | mDNS 自动发现局域网 IPP/AirPrint 打印机并自动连接，**无需填 IP** |
| `ipp` | 已知 IP 的 IPP 打印机 | 手动指定 `rawHost`，走标准 IPP 协议 |
| `raw` | 网络打印机（9100 端口） | TCP 9100 直发，热敏/标签/收据打印机常用 |
| `cups` | USB 打印机 / 宿主有 CUPS | 需用 `Dockerfile.cups` 构建（含 cups-client） |
| `file` | 调试 | 输出到 `/data/out`，验证链路用 |

> **自动发现原理**：打印机开启 IPP/AirPrint 后会在局域网广播 `_ipp._tcp` 服务，程序通过 mDNS 监听自动获取 IP、端口、队列。多数现代网络打印机默认开启，AirPrint 兼容机一律支持。

> **注意**：`auto` 模式需要 **host 网络**（mDNS 多播在 bridge 网络下受限）。docker-compose 已配置 `network_mode: host`。

> USB 打印机建议先接入宿主 CUPS，再让容器走 `cups` 引擎连宿主 CUPS。

### 存储路径自定义

数据库与打印文件缓存默认在容器内 `/data`（数据库 `printbox.db` + 缓存 `uploads/`），宿主机路径由 compose 的 `volumes` 映射决定：

```yaml
volumes:
  # 默认：当前目录 ./data 映射到容器 /data
  - ./data:/data
  # 换到外接硬盘 / 更大空间：
  # - /vol1/1000/printbox-data:/data
  # 或单独把「打印文件缓存」挂到独立大目录：
  # - ./data:/data
  # - /vol1/1000/big-cache:/data/uploads
```

也可用环境变量改容器内路径（需与上方 volumes 映射对应）：

| 环境变量 | 作用 | 默认值 |
|---|---|---|
| `OP_STORE_PATH` | 数据库文件路径 | `/data/printbox.db` |
| `OP_UPLOAD_DIR` | 打印文件缓存目录 | `/data/uploads` |
| `OP_CODE_TTL` | 取件码有效期（分钟） | `1440` |

---

## 四、文档格式与 Office 转换

PrintBox 底层打印格式是 **PDF**，上传的文件会自动转成 PDF 再打：

| 格式 | 轻量镜像 `printbox:latest` | 完整镜像 `printbox:full` |
|---|---|---|
| PDF | ✅ 直接打 | ✅ |
| 图片（JPG/PNG/GIF） | ✅ 自动转 PDF | ✅ |
| Word / Excel / PPT / RTF / TXT | ❌ 报错提示换镜像 | ✅ LibreOffice 自动转 PDF |

**两个镜像的区别**：

| | `latest`（默认） | `full` |
|---|---|---|
| 体积 | ~12MB | ~400MB+ |
| 内存 | < 50MB | 转换时峰值 ~500MB |
| 依赖 | 无 | LibreOffice |

**需要 Office 转换时，用 full 镜像**：

```bash
# 构建（需原生 arm64 环境或 buildx 交叉构建）
make docker-full

# 或导入预构建的 full 镜像后，把 compose 的 image 改成 printbox:full
```

转换发生在**上传时**（顾客点「上传并计算价格」会等待转换完成，复杂 PPT 可能 5-15 秒），转换结果以 PDF 落盘，取件打印时无需二次转换。默认最多 2 个并发转换，保护 3.6G 内存设备。

> 转换质量：docx/xlsx 基本保真，PPT 的动画/特殊字体/复杂排版可能走样（LibreOffice 通病）。

---

## 五、外网访问

有公网 IP 或无公网 IP 均可，选一种即可：

| 方式 | 前提 | 操作 |
|---|---|---|
| **DDNS + 端口转发（推荐）** | 有公网 IPv4 | 绑定域名，路由器把 `10081` 端口映射到设备 |
| **内网穿透** | 无公网 IP | 用 frp / 各类穿透服务把 `10081` 透出 |
| **反向代理** | 已有域名/网关 | 在 Nginx / Traefik 等反代 `10081` |

外网暴露后，务必设置鉴权：

```bash
# 生成强随机 secret_key
openssl rand -hex 24

# 在 docker-compose.yml 取消注释并填入：
#   - OP_SERVER_TOKEN=<上面生成的值>
```

设置后，管理接口（`/api/summary`、`/api/orders`、`/api/billing`、`/api/devices` 等）需携带请求头 `X-Server-Token` 才能访问；顾客扫码打印 / 隔空打印 / 上传取件等公开流程不受影响。管理后台页面在「系统设置 → 访问令牌」处填入相同 token 即可。

**配置对外地址（二维码指向外网）**：管理后台「系统首页」生成的顾客扫码二维码默认指向当前访问地址。外网开放后，需要在 compose 里配置 `OP_PUBLIC_URL`，让二维码/隔空分享链接指向外网域名：

```yaml
# docker-compose.yml 取消注释并填入你的外网域名：
#   - OP_PUBLIC_URL=https://print.example.com
```

配置后重启容器，后台首页的二维码会指向 `https://print.example.com/`，顾客外网扫码即可进入自助打印页。

---

## 六、接口打印

标准 JSON 协议，对接方只需改域名/端口：

```bash
# 获取打印机
POST http://设备IP:10081/getPrinter
{"secret_key": ""}

# 发起打印
POST http://设备IP:10081/print
{
  "secret_key": "",
  "printer": "打印机名",
  "paper_size": "A4",
  "copies": 1,
  "url": "https://example.com/file.pdf",   # url 或 base64 二选一
  "base64": "..."
}
```

响应：`{"code":0,"data":{"job_id":"..."}}`

---

## 七、记账与支付（商家收款码 + 半自动对账）

采用**商家收款码 + 实付金额确认**的对账模式（无需支付网关资质）：

1. 管理面板「系统设置」上传微信/支付宝收款码、设单价、选支付模式
2. 用户上传文件 → 系统算价 → 显示收款码 + 应付金额
3. 用户扫码支付后，在页面输入**实付金额**，点「我已付款」：
   - 实付金额与订单一致 → 系统自动标记已支付
   - 金额不符 → 记录待管理员核对
4. 管理员在订单列表核对收款通知，点「确认到账」完成对账
5. 「订单记账」看板实时统计今日/本月/累计收入，CSV 导出与微信/支付宝账单对账

**支付模式**（`pay_mode`）：
- `trust` 信任模式：用户付款即发码（无人值守）
- `review` 审核模式：管理员确认到账后才发码（有人值守）

> 若要**全自动确认到账**，需接入支付网关（微信支付 Native / 支付宝当面付），需企业资质 + 对公账户。签约后可在此代码上扩展「网关支付」引擎。

---

## 八、模板打印（可视化设计器）

后台「模板打印」分成两层：**模板管版式、打印数据管内容**，两者分离后同一版式可批量套打。

### 8.1 模板列表页

页面顶部左侧为「创建模板」，右侧依次是搜索框、导入模板、导出模板、批量删除。

- **无模板**：页面下方居中显示插画 + 文案「请创建模板，之后导入打印数据，然后开始批量打印」与「创建模板」入口。
- **有模板**：卡片网格展示，卡片顶部有勾选框，鼠标悬浮时出现红色删除按钮；卡片底部固定两个操作——
  「打印数据」（打开该模板的数据表格弹窗）与「设计模板」（进入全屏设计器）。
- **批量删除**：勾选任意卡片后出现底部操作条，支持全选 / 取消选择 / 删除所选。
- **不提供分页**，全部模板在单页内滚动浏览。

导入/导出为 JSON 包（`version / exported_at / app / templates / records`）：

```bash
# 导出全部模板（?ids= 指定部分；?records=1 一并导出打印数据）
GET  /api/templates/export?records=1

# 导入：ID 冲突时生成新 ID，不覆盖现有模板；?rename=1 同名自动加 (2)
POST /api/templates/import?rename=1
```

删除模板会**级联删除**该模板下的全部打印数据。

### 8.2 打印数据

每条数据 = 一份业务单据（扁平字段 + `rows` 明细），在「打印数据」弹窗内以表格展示：
数据标题、模板字段各列、表格列、更新时间、行内「编辑 / 打印 / 删除」。

- **新增 / 编辑**：按模板定义的字段动态生成表单；标题留空时自动取 `title` / `name` / `code` / `order_no`，都没有则跳过日期类字段取第一个有值字段。
- **导入 CSV**：首行为表头。表头会依次按「明细列 key → 明细列标题 → 模板字段 key → 模板字段显示名」匹配，
  中文表头（如「名称」「标题」）也能正确落位；匹配到明细列的值进入 `rows`，其余进入扁平字段。
- **批量打印**：勾选多条后统一打印，可指定份数、打印机与 DPI。

```bash
GET    /api/template-records?template_id=xxx
GET    /api/template-records/count
POST   /api/template-records
DELETE /api/template-records/:id
POST   /api/template-records/batch-delete
POST   /api/template-records/print
```

### 8.3 全屏设计器

顶栏从左到右：返回、模板名、组件插入（文本 / 矩形 / 椭圆 / 直线 / 图片 / 条码 / 表格 / 更多）、
缩放（− 百分比 +）、对齐与分布、设置、预览、保存。

- **双标尺**：上方与左侧各一条 mm 刻度标尺（含负值），随画布滚动实时联动。
- **纸张**：白色纸张带网格，上方标注「第1页 / A4 / 210 × 297 mm」；右侧为 `#1` 页码与刷新、清空按钮；
  右下角为浮动缩放按钮组（放大 / 缩小 / 适应窗口）。
- **交互**：拖动虚线框调整位置，点击选中后右侧属性面板可改字段名、显示名、默认值、对齐、坐标、宽高、字号；
  表格可增删行列。
- **坐标单位**：毫米（mm），原点在页面**左下角**（与 PDF 坐标一致）；`Y` 指距页面底部的高度。
- **表格**：列 `key` 对应 `rows` 里每个对象的键；列宽填 `0` 表示自动均分剩余宽度。

### 8.4 单次接口调用

```json
{
  "template_id": "tpl_a4",
  "copies": 1,
  "dpi": 200,
  "data": {
    "title": "销售出库单",
    "date": "2026-11-04",
    "rows": [
      {"name": "A4 复印纸", "qty": 10, "price": "25.00"},
      {"name": "中性笔 0.5mm", "qty": 3, "price": "4.50"}
    ]
  }
}
```

> 只有一行数据时也可以省略 `rows`，直接把列键写在 `data` 里。

### 中文为什么一定能打出来

模板内容不是「用字体写文字」，而是先把整页渲染成 **1 位深位图**，再以 PDF `ImageMask`
嵌入（`/BitsPerComponent 1 /Decode [1 0]`）。因此：

- 不依赖阅读器/打印机本地字体，任何渲染器都按像素原样输出，不会再出现乱码或方框；
- 中文字体**内嵌在二进制里**（文泉驿微米黑 GB2312 子集，约 1.2MB），scratch 镜像也能出中文；
- 需要更高字形质量或生僻字时，用 `OP_TEMPLATE_FONT=/path/to/font.ttf` 指定任意
  **TrueType 轮廓**字体（CFF 轮廓的 OTF/TTC 如 Noto Sans CJK 无法解析，会自动跳过）；
- 代价是输出为黑白位图，`dpi` 可选 150 / 200 / 300，A4@200dpi 单页约 5KB。

---

## 九、本地构建与发布

版本号保存在 `VERSION` 文件，编译时通过 `-ldflags` 注入，`/api/device` 会返回对应版本。

```bash
# 查看当前版本
make version

# 版本号 patch +1（写回 VERSION 文件）
make bump

# 交叉编译 arm64 二进制（12MB）
make build-arm64

# 构建 arm64 镜像（version + latest 双标签）
make docker

# 一键发布：bump 版本 + 编译 + 构建镜像 + 打包 tar
make release
```

> 发布产物为 `printbox-<版本>-arm64.tar`（内含 `latest` 标签），`docker load` 后即可直接 `docker compose up -d`。

---

## 十、目录结构

```
printbox/
├── cmd/server/main.go        # 入口
├── internal/
│   ├── config/               # 配置加载（YAML + 环境变量）
│   ├── router/               # HTTP 路由（打印 + 扩展 + 鉴权）
│   ├── service/              # 业务逻辑（打印/取件/隔空/记账/设备）
│   ├── printer/              # 打印引擎（file/raw/cups/ipp）
│   ├── discovery/            # mDNS 打印机自动发现
│   ├── pdf/                  # 图片转 PDF + 模板排版渲染（纯 Go，内嵌中文字体）
│   ├── convert/              # Office 转 PDF（LibreOffice 封装，含并发保护）
│   ├── store/                # SQLite 持久化（纯 Go 驱动；template_record.go 存打印数据）
│   └── web/                  # 内嵌管理面板（顾客页/后台/隔空页）
├── scripts/
│   ├── bump-version.sh       # 版本号 patch +1
│   └── release.sh            # 一键发布（bump + 编译 + 打包）
├── VERSION                   # 当前版本号
├── Dockerfile                # 默认镜像（scratch，约 12MB）
├── Dockerfile.cups           # CUPS 变体（含 cups-client）
├── Dockerfile.full           # 完整镜像（含 LibreOffice，支持 Office 转换）
├── docker-compose.yml
├── config.example.yml
└── Makefile
```
