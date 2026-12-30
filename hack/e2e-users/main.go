/*
Copyright 2026 The ide-workspaces Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Command e2e-users creates and removes the local users of the end-to-end test (FP6-F-03) with
// the web UI's own store, so the test needs no admin password and works on any kind cluster.
//
//	e2e-users create <name>[:<role>]...  creates local users (admins with ":admin", image
//	                                     maintainers with ":image-maintainer") with random
//	                                     passwords; prints JSON
//	e2e-users delete <name>...           deletes them with their workspaces and volumes
//	e2e-users delete-template <name>...  deletes templates the test created in the UI (FP8-F-10)
//
// It only ever deletes users it created itself: they carry the label ide.appscape.xyz/e2e.
// Templates created in the UI carry no label; it deletes only names with the test's prefix "e2e"
// that are not managed by Helm.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrl "sigs.k8s.io/controller-runtime/pkg/client/config"

	idev1alpha1 "github.com/alirionx/ide-workspaces/api/v1alpha1"
	"github.com/alirionx/ide-workspaces/internal/naming"
	"github.com/alirionx/ide-workspaces/internal/webui/auth"
	"github.com/alirionx/ide-workspaces/internal/webui/k8s"
)

// labelE2E marks the users of the end-to-end test with the value "true"; testPrefix starts the
// names of the templates it creates.
const (
	labelE2E   = "ide.appscape.xyz/e2e"
	yes        = "true"
	testPrefix = "e2e"
)

// Credentials of a created user, printed as JSON.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func main() {
	namespace := flag.String("password-namespace", "ide-workspaces-passwords", "namespace of the password Secrets")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: e2e-users [-password-namespace ns] create|delete <name>...")
	}
	flag.Parse()
	if flag.NArg() < 2 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := run(ctx, *namespace, flag.Arg(0), flag.Args()[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "e2e-users:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, namespace, command string, names []string) error {
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	scheme, err := k8s.Scheme()
	if err != nil {
		return err
	}
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	store := &k8s.Store{Client: c, PasswordNamespace: namespace}
	switch command {
	case "create":
		out := make([]Credentials, 0, len(names))
		for _, name := range names {
			creds, err := create(ctx, store, name)
			if err != nil {
				return err
			}
			out = append(out, creds)
		}
		// The random passwords of throwaway kind users go to the calling test only, never to a log.
		return json.NewEncoder(os.Stdout).Encode(out) //nolint:gosec // G117: see above

	case "delete-template":
		var errs []error
		for _, name := range names {
			errs = append(errs, removeTemplate(ctx, store, name))
		}
		return errors.Join(errs...)

	case "delete":
		var errs []error
		for _, name := range names {
			errs = append(errs, remove(ctx, store, name))
		}
		return errors.Join(errs...)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

// create makes a local user who may sign in without a password change; "name:admin" an admin,
// "name:image-maintainer" an image maintainer (FP11-F-01).
func create(ctx context.Context, store *k8s.Store, arg string) (Credentials, error) {
	name, suffix, _ := strings.Cut(arg, ":")
	role := idev1alpha1.RoleUser
	switch suffix {
	case "":
	case string(idev1alpha1.RoleAdmin), string(idev1alpha1.RoleImageMaintainer):
		role = idev1alpha1.UserRole(suffix)
	default:
		return Credentials{}, fmt.Errorf("unknown role %q in %s", suffix, arg)
	}
	if err := naming.ValidateNewUsername(name); err != nil {
		return Credentials{}, err
	}
	password, err := auth.RandomString(18)
	if err != nil {
		return Credentials{}, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return Credentials{}, err
	}
	user := &idev1alpha1.WorkspaceUser{
		Name:   name,
		Labels: map[string]string{labelE2E: yes},
		Spec: idev1alpha1.WorkspaceUserSpec{
			DisplayName: "E2E " + name, Role: role,
			Auth: idev1alpha1.UserAuth{Type: idev1alpha1.AuthLocal, Local: &idev1alpha1.LocalAuth{
				PasswordSecretRef: idev1alpha1.SecretReference{Name: naming.PasswordSecretName(name)},
			}},
			// No limits, whatever the default of the cluster is (FP-9).
			Limits: &idev1alpha1.UserLimits{},
		},
	}
	if err := store.CreateUser(ctx, user); err != nil {
		return Credentials{}, fmt.Errorf("creating the user %s: %w", name, err)
	}
	if err := store.SetPasswordHash(ctx, name, hash); err != nil {
		return Credentials{}, fmt.Errorf("storing the password of %s: %w", name, err)
	}
	return Credentials{Username: name, Password: password}, nil
}

// removeTemplate deletes a template the test created, also when a failed run left it behind.
func removeTemplate(ctx context.Context, store *k8s.Store, name string) error {
	if !strings.HasPrefix(name, testPrefix) {
		return fmt.Errorf("refusing to delete the template %s: it lacks the test's prefix %q", name, testPrefix)
	}
	t, err := store.GetTemplate(ctx, name)
	if errors.Is(err, k8s.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if t.Labels[naming.LabelManagedBy] != "" {
		return fmt.Errorf("refusing to delete the template %s: it is managed by %s", name, t.Labels[naming.LabelManagedBy])
	}
	return store.DeleteTemplate(ctx, t)
}

// remove deletes a user of the test with everything in its namespace: workspaces with their data,
// then leftover volumes, then the user and its password. The operator removes the namespace.
func remove(ctx context.Context, store *k8s.Store, name string) error {
	user, err := store.GetUser(ctx, name)
	if errors.Is(err, k8s.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if user.Labels[labelE2E] != yes {
		return fmt.Errorf("refusing to delete %s: it was not created by the end-to-end test", name)
	}
	c, ns := store.Client, naming.Namespace(name)

	var list idev1alpha1.WorkspaceList
	if err := c.List(ctx, &list, client.InNamespace(ns)); err != nil {
		return err
	}
	for i := range list.Items {
		ws := &list.Items[i]
		patch := client.MergeFrom(ws.DeepCopy())
		if ws.Annotations == nil {
			ws.Annotations = map[string]string{}
		}
		ws.Annotations[idev1alpha1.AnnotationDeleteData] = yes
		if err := c.Patch(ctx, ws, patch); client.IgnoreNotFound(err) != nil {
			return err
		}
		if err := c.Delete(ctx, ws); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	if err := c.DeleteAllOf(ctx, &corev1.PersistentVolumeClaim{}, client.InNamespace(ns)); err != nil &&
		!apierrors.IsNotFound(err) {
		return err
	}
	if err := store.DeleteUser(ctx, user); err != nil {
		return err
	}
	return store.DeletePasswordSecret(ctx, name)
}
