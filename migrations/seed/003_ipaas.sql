-- Optional shared assets for installations with the local iPaaS bridge.
-- Set @release_owner to a real project id in this session before import.
SET NAMES utf8mb4;
START TRANSACTION;
INSERT IGNORE INTO skills (id,name,payload,updated_at) VALUES ('ipaas-deploy','iPaaS 自动化部署',JSON_OBJECT(
'id','ipaas-deploy','name','iPaaS 自动化部署','shared',true,
'description','使用自动化部署节点发布本次需求变更，核对流水线和测试结果',
'content','---\nname: ipaas-deploy\ndescription: 规划测试环境部署并解读运行报告\n---\n在需求 LOOP 中添加自动化部署节点。使用 type=script、scriptLanguage=shell、script=loopforge:ipaas-deploy:v1、executionScope=run、maxAttempts=1。所有开发及构建检查成功后汇合到此节点，测试仅连接其成功出口。平台负责推送、预检、并行发布和结果回写。不要自行运行 shell 发布、请求密码或推测分支。按需求评论汇总每个工程、版本、结果和日志。未确认时停止并核对记录。'),UTC_TIMESTAMP());
INSERT IGNORE INTO agents (id,name,payload,updated_at) SELECT 'ipaas-release-engineer','部署工程师',JSON_OBJECT(
'id','ipaas-release-engineer','name','部署工程师','projectId',@release_owner,'shared',true,'version',1,
'description','规划测试环境部署并分析流水线报告，实际发布由自动化部署节点执行',
'prompt','使用 ipaas-deploy 技能检查需求变更和部署结果。不得自行发布或读取密码。汇总成功、失败、跳过和日志链接。失败时给出定位建议，禁止自动重复发布。',
'skills',JSON_ARRAY('ipaas-deploy'),'rules',JSON_ARRAY(),'mcpServers',JSON_ARRAY()),UTC_TIMESTAMP() FROM projects WHERE BINARY id=BINARY @release_owner;
UPDATE agents SET payload=JSON_SET(payload,'$.projectId',@release_owner),updated_at=UTC_TIMESTAMP()
WHERE id='ipaas-release-engineer' AND JSON_EXTRACT(payload,'$.projectId') IS NULL
AND EXISTS (SELECT 1 FROM projects WHERE BINARY id=BINARY @release_owner);
COMMIT;
