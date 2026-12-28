# iPaaS 测试环境部署

平台管理员安装已验证的 Python 客户端，使用独立运行账号完成 setup。单元文件中的 User 和 IPAAS_CLIENT 按实际安装调整。客户端和私有配置仅限服务账号读取。将 bridge.py 安装到 /opt/loopforge/bin/ipaas-bridge.py，安装两个 systemd 单元并启用 loopforge-deploy.socket。设置平台环境变量 LOOPFORGE_DEPLOY_SOCKET=/run/loopforge-deploy.sock，确保双方均可读取同一 LOOPFORGE_REPOSITORY_CATALOG_FILE。导入 migrations/seed/003_ipaas.sql 前，在同一数据库会话设置 @release_owner 为维护角色的项目 ID。角色跨项目共享，说明技能全局可见。

在 LOOP 设计器的控制区添加「自动化部署」。所有开发、审核和构建检查必须在上游完成，测试仅连接在其成功出口。仅适用于本机执行的需求，使用负责人 Git 身份。按检出基线识别工作分支差异，复用已有分支时包含相对基线的历史差异。请使用独立需求分支。自动提交推送后核对远端 SHA。平台按分支发布，提交号记录核对时的分支头，发布期间不要另行推送。全批预检，测试环境 envid=0、canary=0。发布记录保存在服务账号的 history.db，报告见需求评论及运行记录。

同一次运行重跑节点会跳过已成功的相同工程、分支和 SHA。默认每 20 秒查询，12 分钟仍非 4 按失败处理。节点可设间隔 5–300 秒、超时 1–60 分钟，间隔不超过总时长。计时从各流水线返回编号开始，截止时补查一次，最后一次请求最多等待 5 秒。更新旧安装时同步升级 bridge 和服务单元的 RuntimeMaxSec，并执行 systemctl daemon-reload。重发之前检查原流水线，超时不会取消平台任务。查询异常只续查原 ID。中断或提交状态未知时先核对平台记录，禁止盲目重发。单机部署，勿将套接字或凭据挂入工作区。流程作者负责将审核及构建节点放在部署之前。

测试使用 python3 -B -m unittest 及 go test ./internal/engine ./internal/gitwork -run Deployment。

工程范围留空时并行发布全部变更工程，指定子集时请填写本需求可写工程名，用英文逗号分隔。产物在 deploy/ 下，支持调整计划、结果和报告路径。失败始终阻止测试，可选择是否将报告同步至需求评论。新建节点默认启用失败分析，旧节点保留原开关，部署提示词在主配置里编辑，默认文案跟随间隔和超时调整。启用分析后向共享模型提交角色、技能说明、提示词和流水线结果，不读取构建日志。请勿在提示词中填写凭据。

## member-python 例外

仅清单中名称和仓库名均为 member-python 的工程走本机 Docker。沿用开发分支、变更检测、推送校验和失败停止规则。平台从已确认的提交导出 app/ 和 requirements.txt，未压缩归档上限 16 MiB。节点只包含该工程时无需 iPaaS 登录。混合批次统一预检后并发执行，Docker 按容器健康状态判定，不产生流水线编号。

管理员将已审核的 Dockerfile、compose.yaml 和 runtime.env 放在 /etc/loopforge-member-python/ 下，由 root 管理。服务名 api，镜像 member-python:local，容器 member-python-api-1，必须配置健康检查。分支提交不能覆盖这些文件。安装 member_worker.py 到 /opt/loopforge/bin/member-worker.py，安装同目录的 loopforge-member-python 两个 systemd 单元，SocketUser 与本机部署桥账号一致。执行 systemctl daemon-reload 并启用 loopforge-member-python.socket。只有专用工作进程使用 Docker 组权限，部署桥和业务容器均无需访问 Docker 套接字。构建失败保持旧版本，切换或健康检查失败尝试恢复旧镜像。

## 需求、任务与分支

先应用 migrations/057_issue_ipaas_links.sql 和 migrations/seed/004_ipaas_links.sql。在桥接服务设置 IPAAS_TASK_CONFIG，指向仅服务账号可读的 JSON 文件，配置 category、priority、teamid、director、relater、developer 和 tester。复用现有部署客户端登录，任务和分支均使用服务账号。平台配置好 LOOPFORGE_DEPLOY_SOCKET 和 LOOPFORGE_REPOSITORY_CATALOG_FILE 后启用 LOOPFORGE_IPAAS_LINKS=1。目录中的服务名和克隆地址应与项目配置一致。

在项目新会话输入「创建需求：积分规则升级」，再输入「给 fund 创建分支」。需要第二个工程时在同一会话输入「给 gaea 创建分支」。无需求时可直接指定工程请求建分支。确认模式需先批准。每条需求复用同一任务，每个工程分别记录分支。仅支持 master 基线，member-python 继续走原流程。删除需求仅清理本地关联，远端记录保留。

pending 或 unknown 表示未确认，需由管理员核对 iPaaS 后处理，切勿直接重发。rejected 表示明确拒绝，可在修复配置后重新请求。

## Java 8 沙箱与评审返工

对 Linux amd64 的内置 Docker 运行环境，可使用 Dockerfile.java8 扩展当前镜像。准备 Amazon Corretto 8.514.01.1 的 Linux x64 JDK 和 Apache Maven 3.9.11 二进制压缩包，分别命名为 corretto.tar.gz、apache.tar.gz。构建时通过 --build-arg BASE 指定当前平台镜像。验证后将服务的 AGENTFLOW_ISOLATED_IMAGE 指向新镜像。自定义 Dockerfile 和远程执行机器需分别管理环境。私有 Maven 仓库与凭据由运行环境提供，不放入镜像。

已有安装执行迁移 058，通用后端交付模板的独立评审会退回实现节点，最多两轮后转人工确认。自定义流程和历史运行保留原配置。

启用 iPaaS 后，受管工程的已有开发分支必须有当前需求对应的任务和分支回执。旧运行缺少关联时保留工作区，先核对本地提交，关联正式分支后再从需求派发并迁移未推送的改动。工程清单与克隆地址允许末尾 .git 或斜杠不同，主机和命名空间须一致。
