package projects

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestServiceCRUD(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")
	userID := int64(1)

	ctx := context.TODO()
	// Create project
	p, err := svc.CreateProject(ctx, userID, "My Project")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	if p.ID == "" || p.Name != "My Project" {
		t.Fatalf("unexpected project: %+v", p)
	}
	// Metadata exists
	meta := filepath.Join(tmp, "users", "1", "projects", p.ID, ".meta", "project.json")
	if _, err := os.Stat(meta); err != nil {
		t.Fatalf("meta not found: %v", err)
	}

	// List projects
	list, err := svc.ListProjects(ctx, userID)
	if err != nil {
		t.Fatalf("ListProjects error: %v", err)
	}
	if len(list) != 1 || list[0].ID != p.ID {
		t.Fatalf("unexpected list: %+v", list)
	}

	// Create dir and upload file
	if err := svc.CreateDir(ctx, userID, p.ID, "/data"); err != nil {
		t.Fatalf("CreateDir error: %v", err)
	}
	body := strings.NewReader("hello")
	if err := svc.UploadFile(ctx, userID, p.ID, "/data", "a.txt", body); err != nil {
		t.Fatalf("UploadFile error: %v", err)
	}

	// List tree
	entries, err := svc.ListTree(ctx, userID, p.ID, "/data")
	if err != nil {
		t.Fatalf("ListTree error: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "a.txt" || entries[0].Type != "file" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	// Delete file
	if err := svc.DeleteFile(ctx, userID, p.ID, "/data/a.txt"); err != nil {
		t.Fatalf("DeleteFile error: %v", err)
	}
	entries, err = svc.ListTree(ctx, userID, p.ID, "/data")
	if err != nil {
		t.Fatalf("ListTree error: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty dir after delete, got: %+v", entries)
	}

	// Create nested folder and file, then delete the folder
	if err := svc.CreateDir(ctx, userID, p.ID, "/data/dir"); err != nil {
		t.Fatalf("CreateDir nested error: %v", err)
	}
	body2 := strings.NewReader("nested")
	if err := svc.UploadFile(ctx, userID, p.ID, "/data/dir", "n.txt", body2); err != nil {
		t.Fatalf("UploadFile nested error: %v", err)
	}
	// Sanity check listing
	entries, err = svc.ListTree(ctx, userID, p.ID, "/data")
	if err != nil {
		t.Fatalf("ListTree after nested create error: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "dir" || entries[0].Type != "dir" {
		t.Fatalf("unexpected entries after nested create: %+v", entries)
	}
	// Delete directory recursively
	if err := svc.DeleteFile(ctx, userID, p.ID, "/data/dir"); err != nil {
		t.Fatalf("DeleteFile directory error: %v", err)
	}
	entries, err = svc.ListTree(ctx, userID, p.ID, "/data")
	if err != nil {
		t.Fatalf("ListTree after dir delete error: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty dir after dir delete, got: %+v", entries)
	}

}

func TestServiceMountProjectUsesHostDirectoryWithoutOwningIt(t *testing.T) {
	t.Parallel()
	workdir := t.TempDir()
	hostRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostRoot, "existing.txt"), []byte("host data"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(workdir, "")
	project, err := svc.MountProject(context.Background(), 0, "Mounted", hostRoot)
	if err != nil {
		t.Fatalf("MountProject() error = %v", err)
	}
	resolvedHostRoot, err := filepath.EvalSymlinks(hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	if !project.Mounted || project.RootPath != resolvedHostRoot {
		t.Fatalf("project = %+v, want mounted root %q", project, resolvedHostRoot)
	}
	restartedService := NewService(workdir, "")
	persisted, err := restartedService.ListProjects(context.Background(), 0)
	if err != nil {
		t.Fatalf("ListProjects() after restart error = %v", err)
	}
	if len(persisted) != 1 || persisted[0].ID != project.ID || persisted[0].Name != "Mounted" || persisted[0].RootPath != resolvedHostRoot {
		t.Fatalf("persisted mount = %+v, want stable id/name/root from %+v", persisted, project)
	}
	remounted, err := restartedService.MountProject(context.Background(), 0, "Different name", hostRoot)
	if err != nil {
		t.Fatalf("MountProject() existing mount error = %v", err)
	}
	if remounted.ID != project.ID || remounted.Name != project.Name {
		t.Fatalf("remounted project = %+v, want stable identity %+v", remounted, project)
	}
	entries, err := svc.ListTree(context.Background(), 0, project.ID, ".")
	if err != nil || len(entries) != 1 || entries[0].Name != "existing.txt" {
		t.Fatalf("ListTree() = %+v, %v", entries, err)
	}
	if err := svc.UploadFile(context.Background(), 0, project.ID, ".", "created.txt", strings.NewReader("new")); err != nil {
		t.Fatalf("UploadFile() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(hostRoot, "created.txt")); err != nil {
		t.Fatalf("mounted file was not written to host root: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(hostRoot, "existing.txt")); err != nil || string(data) != "host data" {
		t.Fatalf("host directory was modified: %q, %v", data, err)
	}
}

func TestServiceUnmountProjectRemovesOnlyRegistryEntry(t *testing.T) {
	t.Parallel()
	workdir := t.TempDir()
	hostRoot := t.TempDir()
	hostFile := filepath.Join(hostRoot, "keep.txt")
	if err := os.WriteFile(hostFile, []byte("host data"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := NewService(workdir, "")
	project, err := service.MountProject(context.Background(), 0, "Mounted", hostRoot)
	if err != nil {
		t.Fatalf("MountProject() error = %v", err)
	}

	if err := service.UnmountProject(context.Background(), 0, project.ID); err != nil {
		t.Fatalf("UnmountProject() error = %v", err)
	}
	if data, err := os.ReadFile(hostFile); err != nil || string(data) != "host data" {
		t.Fatalf("host file after unmount = %q, %v", data, err)
	}
	projects, err := service.ListProjects(context.Background(), 0)
	if err != nil {
		t.Fatalf("ListProjects() error = %v", err)
	}
	if len(projects) != 0 {
		t.Fatalf("projects after unmount = %+v, want none", projects)
	}
}

func TestServiceUnmountProjectRejectsManagedProject(t *testing.T) {
	t.Parallel()
	service := NewService(t.TempDir(), "")
	project, err := service.CreateProject(context.Background(), 0, "Managed")
	if err != nil {
		t.Fatal(err)
	}

	if err := service.UnmountProject(context.Background(), 0, project.ID); err == nil {
		t.Fatal("UnmountProject() should reject a managed project")
	}
}

func TestServiceDeleteProjectRemovesManagedProjectAndRejectsMounted(t *testing.T) {
	t.Parallel()
	workdir := t.TempDir()
	hostRoot := t.TempDir()
	hostFile := filepath.Join(hostRoot, "keep.txt")
	if err := os.WriteFile(hostFile, []byte("host data"), 0o644); err != nil {
		t.Fatal(err)
	}

	service := NewService(workdir, "")
	ctx := context.Background()

	managed, err := service.CreateProject(ctx, 0, "Stale Eval")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.UploadFile(ctx, 0, managed.ID, ".", "note.txt", strings.NewReader("hi")); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteProject(ctx, 0, managed.ID); err != nil {
		t.Fatalf("DeleteProject() error = %v", err)
	}
	if err := service.DeleteProject(ctx, 0, managed.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second DeleteProject() error = %v, want os.ErrNotExist", err)
	}

	mounted, err := service.MountProject(ctx, 0, "Mounted", hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteProject(ctx, 0, mounted.ID); err == nil {
		t.Fatal("DeleteProject() must reject mounted host folders")
	}
	if data, err := os.ReadFile(hostFile); err != nil || string(data) != "host data" {
		t.Fatalf("host file was modified or removed: %q, %v", data, err)
	}
}

func TestDeleteTemporaryProjectRejectsPersistentAndMountedProjects(t *testing.T) {
	t.Parallel()
	service := NewService(t.TempDir(), "")
	ctx := context.Background()
	persistent, err := service.CreateProject(ctx, 0, "Persistent")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteTemporaryProject(ctx, 0, persistent.ID); err == nil {
		t.Fatal("DeleteTemporaryProject() should reject persistent projects")
	}
	mounted, err := service.MountProject(ctx, 0, "Mounted", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteTemporaryProject(ctx, 0, mounted.ID); err == nil {
		t.Fatal("DeleteTemporaryProject() should reject mounted projects")
	}
	temporary, err := service.CreateProjectKind(ctx, 0, "Temporary", ProjectKindTemporary)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteTemporaryProject(ctx, 0, temporary.ID); err != nil {
		t.Fatalf("DeleteTemporaryProject() error = %v", err)
	}
}

func TestListProjectsWithUsageOption(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")
	userID := int64(13)
	ctx := context.Background()

	project, err := svc.CreateProject(ctx, userID, "Usage")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	if err := svc.UploadFile(ctx, userID, project.ID, ".", "notes.txt", strings.NewReader("hello")); err != nil {
		t.Fatalf("UploadFile error: %v", err)
	}

	withoutUsage, err := svc.ListProjectsWithUsage(ctx, userID, false)
	if err != nil {
		t.Fatalf("ListProjectsWithUsage(false) error: %v", err)
	}
	if len(withoutUsage) != 1 {
		t.Fatalf("expected one project without usage, got: %+v", withoutUsage)
	}
	if withoutUsage[0].Bytes != 0 || withoutUsage[0].FileCount != 0 {
		t.Fatalf("expected empty usage fields, got bytes=%d files=%d", withoutUsage[0].Bytes, withoutUsage[0].FileCount)
	}

	withUsage, err := svc.ListProjectsWithUsage(ctx, userID, true)
	if err != nil {
		t.Fatalf("ListProjectsWithUsage(true) error: %v", err)
	}
	if len(withUsage) != 1 {
		t.Fatalf("expected one project with usage, got: %+v", withUsage)
	}
	if withUsage[0].Bytes < 5 || withUsage[0].FileCount < 1 {
		t.Fatalf("expected computed usage, got bytes=%d files=%d", withUsage[0].Bytes, withUsage[0].FileCount)
	}
}

func TestServiceMove(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")
	userID := int64(7)

	ctx := context.TODO()
	proj, err := svc.CreateProject(ctx, userID, "Mover")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	root := filepath.Join(tmp, "users", "7", "projects", proj.ID)

	if err := svc.CreateDir(ctx, userID, proj.ID, "/src"); err != nil {
		t.Fatalf("CreateDir error: %v", err)
	}
	if err := svc.UploadFile(ctx, userID, proj.ID, "/src", "a.txt", strings.NewReader("alpha")); err != nil {
		t.Fatalf("UploadFile error: %v", err)
	}

	// Move file to project root
	if err := svc.MovePath(ctx, userID, proj.ID, "/src/a.txt", "a.txt"); err != nil {
		t.Fatalf("MovePath file error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("expected file at destination: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected source file removed, stat err=%v", err)
	}

	// Prepare a directory move
	if err := svc.CreateDir(ctx, userID, proj.ID, "/src/assets"); err != nil {
		t.Fatalf("CreateDir nested error: %v", err)
	}
	if err := svc.UploadFile(ctx, userID, proj.ID, "/src/assets", "nested.txt", strings.NewReader("body")); err != nil {
		t.Fatalf("UploadFile nested error: %v", err)
	}
	if err := svc.MovePath(ctx, userID, proj.ID, "/src/assets", "assets"); err != nil {
		t.Fatalf("MovePath dir error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "assets", "nested.txt")); err != nil {
		t.Fatalf("expected moved directory contents: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "assets")); !os.IsNotExist(err) {
		t.Fatalf("expected source directory removed, stat err=%v", err)
	}

	// Moving into a descendant should error
	if err := svc.MovePath(ctx, userID, proj.ID, "assets", "assets/subdir/assets"); err == nil {
		t.Fatalf("expected error when moving directory into descendant")
	}

	// Destination collision should error
	if err := svc.UploadFile(ctx, userID, proj.ID, ".", "a.txt", strings.NewReader("dupe")); err != nil {
		t.Fatalf("UploadFile collision prep error: %v", err)
	}
	if err := svc.MovePath(ctx, userID, proj.ID, "assets/nested.txt", "a.txt"); err == nil {
		t.Fatalf("expected error when destination exists")
	}
}

func TestCreateProject_SeedsDefaultSkills(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	sourceSkills := filepath.Join(tmp, "source", "skills")
	if err := os.MkdirAll(filepath.Join(sourceSkills, "skill-a", "references"), 0o755); err != nil {
		t.Fatalf("MkdirAll source skills error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceSkills, "skill-a", "SKILL.md"), []byte("---\nname: skill-a\ndescription: test skill\n---\n\n# Skill A\n"), 0o644); err != nil {
		t.Fatalf("WriteFile SKILL.md error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceSkills, "skill-a", "references", "ref.txt"), []byte("reference"), 0o644); err != nil {
		t.Fatalf("WriteFile reference error: %v", err)
	}

	svc := NewService(tmp, sourceSkills)
	userID := int64(9)

	ctx := context.TODO()
	p, err := svc.CreateProject(ctx, userID, "With Skills")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	if p.SkillsGeneration != 1 {
		t.Fatalf("expected SkillsGeneration=1, got %d", p.SkillsGeneration)
	}

	projectRoot := filepath.Join(tmp, "users", "9", "projects", p.ID)
	skillFile := filepath.Join(projectRoot, "skills", "skill-a", "SKILL.md")
	if _, err := os.Stat(skillFile); err != nil {
		t.Fatalf("seeded SKILL.md not found: %v", err)
	}
	referenceFile := filepath.Join(projectRoot, "skills", "skill-a", "references", "ref.txt")
	b, err := os.ReadFile(referenceFile)
	if err != nil {
		t.Fatalf("seeded reference file not found: %v", err)
	}
	if string(b) != "reference" {
		t.Fatalf("unexpected seeded reference contents: %q", string(b))
	}

	metaPath := filepath.Join(projectRoot, ".meta", "project.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("ReadFile project meta error: %v", err)
	}
	var meta struct {
		SkillsGeneration int64 `json:"skillsGeneration"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatalf("Unmarshal project meta error: %v", err)
	}
	if meta.SkillsGeneration != 1 {
		t.Fatalf("expected meta skillsGeneration=1, got %d", meta.SkillsGeneration)
	}
}

func TestCreateProject_NoDefaultSkills(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")

	p, err := svc.CreateProject(context.TODO(), 11, "No Skills")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	projectRoot := filepath.Join(tmp, "users", "11", "projects", p.ID)
	if _, err := os.Stat(filepath.Join(projectRoot, "skills")); !os.IsNotExist(err) {
		t.Fatalf("expected no skills directory, stat err=%v", err)
	}
	if p.SkillsGeneration != 0 {
		t.Fatalf("expected SkillsGeneration=0, got %d", p.SkillsGeneration)
	}
}

func TestProjectSkillsGenerationBumpsForSkillsDirectory(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")
	userID := int64(12)
	ctx := context.TODO()

	p, err := svc.CreateProject(ctx, userID, "Skills")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	if err := svc.CreateDir(ctx, userID, p.ID, "skills/demo"); err != nil {
		t.Fatalf("CreateDir error: %v", err)
	}
	if got := readSkillsGeneration(t, tmp, userID, p.ID); got != 1 {
		t.Fatalf("expected skills generation after create dir = 1, got %d", got)
	}
	if err := svc.UploadFile(ctx, userID, p.ID, "skills/demo", "SKILL.md", strings.NewReader("---\nname: demo\ndescription: demo\n---\n")); err != nil {
		t.Fatalf("UploadFile error: %v", err)
	}
	if got := readSkillsGeneration(t, tmp, userID, p.ID); got != 2 {
		t.Fatalf("expected skills generation after upload = 2, got %d", got)
	}
	if err := svc.MovePath(ctx, userID, p.ID, "skills/demo/SKILL.md", "skills/demo/RENAMED.md"); err != nil {
		t.Fatalf("MovePath error: %v", err)
	}
	if got := readSkillsGeneration(t, tmp, userID, p.ID); got != 3 {
		t.Fatalf("expected skills generation after move = 3, got %d", got)
	}
	if err := svc.DeleteFile(ctx, userID, p.ID, "skills/demo/RENAMED.md"); err != nil {
		t.Fatalf("DeleteFile error: %v", err)
	}
	if got := readSkillsGeneration(t, tmp, userID, p.ID); got != 4 {
		t.Fatalf("expected skills generation after delete = 4, got %d", got)
	}
}

func readSkillsGeneration(t *testing.T, workdir string, userID int64, projectID string) int64 {
	t.Helper()
	metaPath := filepath.Join(workdir, "users", "12", "projects", projectID, ".meta", "project.json")
	if userID != 12 {
		metaPath = filepath.Join(workdir, "users", strconv.FormatInt(userID, 10), "projects", projectID, ".meta", "project.json")
	}
	data, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatalf("ReadFile project meta error: %v", err)
	}
	var meta struct {
		SkillsGeneration int64 `json:"skillsGeneration"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatalf("Unmarshal project meta error: %v", err)
	}
	return meta.SkillsGeneration
}

func TestServiceListProjectsHidesPulseKindByDefault(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	svc := NewService(tmp, "")
	ctx := context.TODO()
	userID := int64(9)

	chatProject, err := svc.CreateProject(ctx, userID, "Visible Project")
	if err != nil {
		t.Fatalf("CreateProject error: %v", err)
	}
	pulseProject, err := svc.CreateProjectKind(ctx, userID, "Pulse Tasks", ProjectKindPulse)
	if err != nil {
		t.Fatalf("CreateProjectKind error: %v", err)
	}

	list, err := svc.ListProjects(ctx, userID)
	if err != nil {
		t.Fatalf("ListProjects error: %v", err)
	}
	if len(list) != 1 || list[0].ID != chatProject.ID {
		t.Fatalf("expected only normal project in default list, got %+v", list)
	}

	pulseList, err := svc.ListProjectsByKind(ctx, userID, ProjectKindPulse)
	if err != nil {
		t.Fatalf("ListProjectsByKind error: %v", err)
	}
	if len(pulseList) != 1 || pulseList[0].ID != pulseProject.ID {
		t.Fatalf("expected only pulse project in pulse list, got %+v", pulseList)
	}
}
