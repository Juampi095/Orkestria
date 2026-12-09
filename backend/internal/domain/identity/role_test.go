package identity

import "testing"

func TestRolePermissions(t *testing.T) {
	tests := []struct {
		role                      Role
		read, editable, lifecycle bool
	}{
		{RoleOwner, true, true, true},
		{RoleEditor, true, true, false},
		{RoleViewer, true, false, false},
		// Un valor desconocido nunca otorga permisos.
		{Role("admin"), false, false, false},
		{Role(""), false, false, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			if got := tt.role.CanReadWorkflows(); got != tt.read {
				t.Errorf("CanReadWorkflows = %v, want %v", got, tt.read)
			}
			if got := tt.role.CanEditWorkflows(); got != tt.editable {
				t.Errorf("CanEditWorkflows = %v, want %v", got, tt.editable)
			}
			if got := tt.role.CanManageWorkflowLifecycle(); got != tt.lifecycle {
				t.Errorf("CanManageWorkflowLifecycle = %v, want %v", got, tt.lifecycle)
			}
		})
	}
}
