package schemamigrator

const dependencyGraphDBCallsViewQuery = `SELECT
							resource_string_service$$name AS src,
							attribute_string_db$$system AS dest,
							quantilesState(0.5, 0.75, 0.9, 0.95, 0.99)(toFloat64(duration_nano)) AS duration_quantiles_state,
							countIf(status_code = 2) AS error_count,
							count(*) AS total_count,
							toStartOfMinute(timestamp) AS timestamp,
							if(notEmpty(resource.deployment.environment.name::String), resource.deployment.environment.name::String, resource.deployment.environment::String) AS deployment_environment,
							resource.k8s.cluster.name::String AS k8s_cluster_name,
							resource.k8s.namespace.name::String AS k8s_namespace_name
						FROM signoz_traces.signoz_index_v3
						WHERE (dest != '') AND (kind != 2)
						GROUP BY
							timestamp,
							src,
							dest,
							deployment_environment,
							k8s_cluster_name,
							k8s_namespace_name`

const dependencyGraphMessagingCallsViewQuery = `SELECT
							resource_string_service$$name AS src,
							attribute_string_messaging$$system AS dest,
							quantilesState(0.5, 0.75, 0.9, 0.95, 0.99)(toFloat64(duration_nano)) AS duration_quantiles_state,
							countIf(status_code = 2) AS error_count,
							count(*) AS total_count,
							toStartOfMinute(timestamp) AS timestamp,
							if(notEmpty(resource.deployment.environment.name::String), resource.deployment.environment.name::String, resource.deployment.environment::String) AS deployment_environment,
							resource.k8s.cluster.name::String AS k8s_cluster_name,
							resource.k8s.namespace.name::String AS k8s_namespace_name
						FROM signoz_traces.signoz_index_v3
						WHERE (dest != '') AND (kind != 2)
						GROUP BY
							timestamp,
							src,
							dest,
							deployment_environment,
							k8s_cluster_name,
							k8s_namespace_name`

// With enable_analyzer = 0, ClickHouse does not resolve B.resource.<path> in a join.
// getSubcolumn works with both analyzers.
const dependencyGraphServiceCallsViewQuery = `SELECT
							A.resource_string_service$$name AS src,
							B.resource_string_service$$name AS dest,
							quantilesState(0.5, 0.75, 0.9, 0.95, 0.99)(toFloat64(B.duration_nano)) AS duration_quantiles_state,
							countIf(B.status_code = 2) AS error_count,
							count(*) AS total_count,
							toStartOfMinute(B.timestamp) AS timestamp,
							if(notEmpty(getSubcolumn(B.resource, 'deployment.environment.name')::String), getSubcolumn(B.resource, 'deployment.environment.name')::String, getSubcolumn(B.resource, 'deployment.environment')::String) AS deployment_environment,
							getSubcolumn(B.resource, 'k8s.cluster.name')::String AS k8s_cluster_name,
							getSubcolumn(B.resource, 'k8s.namespace.name')::String AS k8s_namespace_name
						FROM signoz_traces.signoz_index_v3 AS A, signoz_traces.signoz_index_v3 AS B
						WHERE (A.resource_string_service$$name != B.resource_string_service$$name) AND (A.span_id = B.parent_span_id)
							AND B.span_id != '' AND A.span_id != ''
						GROUP BY
							timestamp,
							src,
							dest,
							deployment_environment,
							k8s_cluster_name,
							k8s_namespace_name;`
