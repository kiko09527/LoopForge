-- Upgrade the unchanged backend review only. Preserve customized routes.
UPDATE generic_templates
SET payload=JSON_SET(payload,
 '$.Workflow.nodes[3].rejectTo','implement',
 '$.Workflow.nodes[3].onFailure','reject',
 '$.Workflow.nodes[3].maxReworks',2),
 updated_at=UTC_TIMESTAMP()
WHERE id='generic-backend-delivery'
 AND JSON_UNQUOTE(JSON_EXTRACT(payload,'$.Workflow.nodes[2].id'))='implement'
 AND JSON_UNQUOTE(JSON_EXTRACT(payload,'$.Workflow.nodes[3].id'))='review'
 AND JSON_UNQUOTE(JSON_EXTRACT(payload,'$.Workflow.nodes[3].agentId'))='generic-backend-delivery-review'
 AND JSON_EXTRACT(payload,'$.Workflow.nodes[3].rejectTo') IS NULL
 AND JSON_EXTRACT(payload,'$.Workflow.nodes[3].onFailure') IS NULL
 AND COALESCE(JSON_EXTRACT(payload,'$.Workflow.nodes[3].maxReworks'),0)=0
 AND JSON_CONTAINS(payload,'{"source":"implement","target":"review"}','$.Workflow.edges');
