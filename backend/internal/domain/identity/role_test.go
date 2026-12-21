package identity

import "testing"

func TestRolePermissions(t *testing.T) {
	tests := []struct {
		role                         Role
		read, editable, run, archive bool
	}{
		{RoleOwner, true, true, true, true},
		{RoleEditor, true, true, true, false},
		{RoleViewer, true, false, false, false},
		// Un valor desconocido nunca otorga permisos.
		{Role("admin"), false, false, false, false},
		{Role(""), false, false, false, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.role), func(t *testing.T) {
			if got := tt.role.CanReadWorkflows(); got != tt.read {
				t.Errorf("CanReadWorkflows = %v, want %v", got, tt.read)
			}
			if got := tt.role.CanEditWorkflows(); got != tt.editable {
				t.Errorf("CanEditWorkflows = %v, want %v", got, tt.editable)
			}
			if got := tt.role.CanRunWorkflows(); got != tt.run {
				t.Errorf("CanRunWorkflows = %v, want %v", got, tt.run)
			}
			if got := tt.role.CanArchiveWorkflows(); got != tt.archive {
				t.Errorf("CanArchiveWorkflows = %v, want %v", got, tt.archive)
			}
		})
	}
}
