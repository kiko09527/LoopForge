# iPaaS 测试环境部署

平台管理员安装已验证的 Python 客户端，使用独立运行账号完成 setup。单元文件中的 User 和 IPAAS_CLIENT 按实际安装调整。客户端和私有配置仅限服务账号读取。将 bridge.py 安装到 /opt/loopforge/bin/ipaas-bridge.py，安装两个 systemd 单元并启用 loopforge-deploy.socket。设置平台环境变量 LOOPFORGE_DEPLOY_SOCKET=/run/loopforge-deploy.sock，确保双方均可读取同一 LOOPFORGE_REPOSITORY_CATALOG_FILE。导入 migrations/seed/003_ipaas.sql 前，在同一数据库会话设置 @release_owner 为维护角色的项目 ID。角色跨项目共享，说明技能全局可见。

在 LOOP 设计器的控制区添加「自动化部署」。所有开发、审核和构建检查必须在上游完成，测试仅连接在其成功出口。仅适用于本机执行的需求，使用负责人 Git 身份。按检出基线识别工作分支差异，复用已有分支时包含相对基线的历史差异。请使用独立需求分支。自动提交推送后核对远端 SHA。平台按分支发布，提交号记录核对时的分支头，发布期间不要另行推送。全批预检，测试环境 envid=0、canary=0。发布记录保存在服务账号的 history.db，报告见需求评论及运行记录。

同一次运行重跑节点会跳过已成功的相同工程、分支和 SHA。每 20 秒查询，12 分钟仍非 4 按失败处理。重发之前检查原流水线，超时不会取消平台任务。查询异常只续查原 ID。中断或提交状态未知时先核对平台记录，禁止盲目重发。单机部署，勿将套接字或凭据挂入工作区。流程作者负责将审核及构建节点放在部署之前。

测试使用 python3 -B -m unittest 及 go test ./internal/engine ./internal/gitwork -run Deployment。
