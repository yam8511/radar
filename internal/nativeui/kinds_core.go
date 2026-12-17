package nativeui

// Built-in kinds keep their list columns and cells, in list_columns.go and
// list_cells.go. What is here is their overview and, where the list has none
// or another, the badge beside their name.
var coreKindViews = coreWithConditions(mergeKinds(
	coreNetworkKinds, coreNodeKinds, coreBatchKinds, coreStorageKinds, coreAccessKinds, coreAdmissionKinds,
	coreCSRKinds, coreDefinitionKinds, coreClusterKinds, coreDRAKinds, coreSnapshotKinds, coreVPAKinds,
))
