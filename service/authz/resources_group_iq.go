package authz

const ResourceGroupIQ = "group_iq"

var (
	GroupIQRead    = Permission{Resource: ResourceGroupIQ, Action: ActionRead}
	GroupIQOperate = Permission{Resource: ResourceGroupIQ, Action: ActionOperate}
	GroupIQWrite   = Permission{Resource: ResourceGroupIQ, Action: ActionWrite}
)

func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceGroupIQ,
		LabelKey: "Group Detection",
		Actions: []ActionDefinition{
			{
				Action:         ActionRead,
				LabelKey:       "View detection configuration",
				DescriptionKey: "View which groups and models are checked for reasoning quality, with every result.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
			{
				Action:         ActionOperate,
				LabelKey:       "Run detection",
				DescriptionKey: "Start a reasoning check for a group immediately.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
			{
				Action:         ActionWrite,
				LabelKey:       "Edit detection configuration",
				DescriptionKey: "Add, edit and remove the groups and models that are checked.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
		},
	})
}
