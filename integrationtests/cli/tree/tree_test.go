package tree_test

import (
	"strings"

	"github.com/onsi/gomega/gbytes"

	"github.com/rancher/fleet/integrationtests/utils"
	"github.com/rancher/fleet/internal/cmd/cli"
	fleet "github.com/rancher/fleet/pkg/apis/fleet.cattle.io/v1alpha1"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Fleet CLI tree", func() {
	act := func(args []string) (*gbytes.Buffer, *gbytes.Buffer, error) {
		cmd := cli.NewTree()
		args = append([]string{"--kubeconfig", kubeconfigPath}, args...)
		cmd.SetArgs(args)

		buf := gbytes.NewBuffer()
		errBuf := gbytes.NewBuffer()
		cmd.SetOut(buf)
		cmd.SetErr(errBuf)

		err := cmd.Execute()
		return buf, errBuf, err
	}

	createBundle := func(name string, labels map[string]string) *fleet.Bundle {
		bundle := &fleet.Bundle{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
				Labels:    labels,
			},
			Spec: fleet.BundleSpec{
				Targets: []fleet.BundleTarget{
					{ClusterSelector: &metav1.LabelSelector{}},
				},
			},
		}
		Expect(k8sClient.Create(ctx, bundle)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, bundle)
		})
		return bundle
	}

	createBundleDeployment := func(bundle *fleet.Bundle, clusterName, deploymentName string) *fleet.BundleDeployment {
		deployment := &fleet.BundleDeployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      deploymentName,
				Namespace: namespace,
				Labels: map[string]string{
					fleet.BundleLabel:          bundle.Name,
					fleet.BundleNamespaceLabel: bundle.Namespace,
				},
			},
		}
		Expect(k8sClient.Create(ctx, deployment)).To(Succeed())

		content := &fleet.Content{
			ObjectMeta: metav1.ObjectMeta{
				Name: "s-ca3d163bab055381827226140568f3bef7eaac187cebd76878e0b63e9e442",
			},
		}
		Expect(k8sClient.Create(ctx, content)).To(Succeed())

		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, deployment)
			_ = k8sClient.Delete(ctx, content)
		})

		return deployment
	}

	createClusterAndBundleDeployment := func(bundle *fleet.Bundle, clusterName, deploymentName string) *fleet.BundleDeployment {
		cluster := &fleet.Cluster{
			ObjectMeta: metav1.ObjectMeta{
				Name:      clusterName,
				Namespace: namespace,
			},
		}
		Expect(k8sClient.Create(ctx, cluster)).To(Succeed())
		DeferCleanup(func() {
			_ = k8sClient.Delete(ctx, cluster)
		})

		cluster.Status.Namespace = namespace
		Expect(k8sClient.Status().Update(ctx, cluster)).To(Succeed())

		return createBundleDeployment(bundle, clusterName, deploymentName)
	}

	BeforeEach(func() {
		var err error
		namespace, err = utils.NewNamespaceName()
		Expect(err).ToNot(HaveOccurred())
		Expect(k8sClient.Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
			},
		})).To(Succeed())

		DeferCleanup(func() {
			Expect(k8sClient.Delete(ctx, &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: namespace,
				},
			})).To(Succeed())
		})
	})

	When("the root is a bundle", func() {
		It("prints the bundle and its bundle deployments", func() {
			bundle := createBundle("bundle-root", nil)
			deployment := createClusterAndBundleDeployment(bundle, "cluster-1", "bundle-root-cluster-1")

			buf, _, err := act([]string{"--type", "bundle", "--namespace", namespace, bundle.Name})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"bundle "+namespace+" / "+bundle.Name,
				"\tbundledeployment "+deployment.Namespace+" / "+deployment.Name,
			))
		})
	})

	When("user bundles only is set", func() {
		It("skips internal agent bundles", func() {
			userBundle := createBundle("user-bundle", nil)
			agentBundle := createBundle("agent-bundle", map[string]string{
				fleet.InternalBundleLabel: "true",
			})

			createClusterAndBundleDeployment(userBundle, "cluster-1", "user-bundle-cluster-1")
			// bundle deployment not needed for the agent bundle as we're only interested in bundle output.

			buf, _, err := act([]string{"--type", "bundle", "--namespace", namespace, "--user-bundles-only"})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElement("bundle " + namespace + " / " + userBundle.Name))
			Expect(output).NotTo(ContainElement("bundle " + namespace + " / " + agentBundle.Name))
		})
	})

	When("no workload name is provided", func() {
		It("prints the tree of every workload of the given type in the namespace", func() {
			gitRepoA := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-a",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepoA)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepoA)
			})

			gitRepoB := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-b",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepoB)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepoB)
			})

			buf, _, err := act([]string{"--type", "gitrepo", "--namespace", namespace})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"GitRepo "+namespace+" / "+gitRepoA.Name,
				"GitRepo "+namespace+" / "+gitRepoB.Name,
			))
		})
	})

	When("no workload type is provided", func() {
		It("lists workloads of all types without duplicating owned bundles", func() {
			gitRepo := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-root",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepo)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepo)
			})

			gitRepoBundle := &fleet.Bundle{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-root-bundle",
					Namespace: namespace,
					Labels:    map[string]string{fleet.RepoLabel: gitRepo.Name},
				},
				Spec: fleet.BundleSpec{ContentsID: "manifest-id"},
			}
			Expect(k8sClient.Create(ctx, gitRepoBundle)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepoBundle)
			})

			helmOp := &fleet.HelmOp{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "helmop-root",
					Namespace: namespace,
				},
			}
			Expect(k8sClient.Create(ctx, helmOp)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, helmOp)
			})

			helmOpBundle := &fleet.Bundle{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "helmop-root-bundle",
					Namespace: namespace,
					Labels:    map[string]string{fleet.HelmOpLabel: helmOp.Name},
				},
				Spec: fleet.BundleSpec{ContentsID: "manifest-id"},
			}
			Expect(k8sClient.Create(ctx, helmOpBundle)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, helmOpBundle)
			})

			standaloneBundle := &fleet.Bundle{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "standalone-bundle",
					Namespace: namespace,
				},
				Spec: fleet.BundleSpec{ContentsID: "manifest-id"},
			}
			Expect(k8sClient.Create(ctx, standaloneBundle)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, standaloneBundle)
			})

			buf, _, err := act([]string{"--namespace", namespace})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"GitRepo "+namespace+" / "+gitRepo.Name,
				"\tbundle "+namespace+" / "+gitRepoBundle.Name,
				"HelmOp "+namespace+" / "+helmOp.Name,
				"\tbundle "+namespace+" / "+helmOpBundle.Name,
				"bundle "+namespace+" / "+standaloneBundle.Name,
			))
			Expect(output).NotTo(ContainElement("bundle " + namespace + " / " + gitRepoBundle.Name))
			Expect(output).NotTo(ContainElement("bundle " + namespace + " / " + helmOpBundle.Name))
		})
	})

	When("no namespace is provided", func() {
		It("lists workloads across all namespaces", func() {
			otherNamespace, err := utils.NewNamespaceName()
			Expect(err).ToNot(HaveOccurred())
			Expect(k8sClient.Create(ctx, &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: otherNamespace,
				},
			})).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, &corev1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: otherNamespace,
					},
				})
			})

			gitRepoA := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-in-first-namespace",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepoA)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepoA)
			})

			gitRepoB := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-in-second-namespace",
					Namespace: otherNamespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepoB)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepoB)
			})

			buf, _, err := act([]string{"--type", "gitrepo"})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"GitRepo "+namespace+" / "+gitRepoA.Name,
				"GitRepo "+otherNamespace+" / "+gitRepoB.Name,
			))
		})
	})

	When("the root is a GitRepo", func() {
		It("prints the GitRepo, its bundles and their bundle deployments", func() {
			gitRepo := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-root",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepo)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepo)
			})

			bundle := createBundle("gitrepo-root-bundle", map[string]string{
				fleet.RepoLabel: gitRepo.Name,
			})
			deployment := createClusterAndBundleDeployment(bundle, "cluster-1", "gitrepo-root-bundle-cluster-1")

			buf, _, err := act([]string{"--type", "gitrepo", "--namespace", namespace, gitRepo.Name})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"GitRepo "+namespace+" / "+gitRepo.Name,
				"\tbundle "+namespace+" / "+bundle.Name,
				"\t\tbundledeployment "+deployment.Namespace+" / "+deployment.Name,
			))
		})
	})

	When("the root is a HelmOp", func() {
		It("prints the HelmOp, its bundles and their bundle deployments", func() {
			helmOp := &fleet.HelmOp{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "helmop-root",
					Namespace: namespace,
				},
				Spec: fleet.HelmOpSpec{
					BundleSpec: fleet.BundleSpec{
						Targets: []fleet.BundleTarget{
							{ClusterSelector: &metav1.LabelSelector{}},
						},
					},
				},
			}
			Expect(k8sClient.Create(ctx, helmOp)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, helmOp)
			})

			bundle := createBundle("helmop-root-bundle", map[string]string{
				fleet.HelmOpLabel: helmOp.Name,
			})
			deployment := createClusterAndBundleDeployment(bundle, "cluster-1", "helmop-root-bundle-cluster-1")

			buf, _, err := act([]string{"--type", "helmop", "--namespace", namespace, helmOp.Name})
			Expect(err).NotTo(HaveOccurred())

			output := strings.Split(string(buf.Contents()), "\n")
			Expect(output).To(ContainElements(
				"HelmOp "+namespace+" / "+helmOp.Name,
				"\tbundle "+namespace+" / "+bundle.Name,
				"\t\tbundledeployment "+deployment.Namespace+" / "+deployment.Name,
			))
		})
	})

	When("the workload does not exist", func() {
		It("prints an error", func() {
			_, _, err := act([]string{"--type", "gitrepo", "--namespace", namespace, "missing-gitrepo"})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to get gitrepo " + namespace + "/missing-gitrepo"))
			Expect(err.Error()).To(ContainSubstring("not found"))
		})
	})

	When("no bundles can be found for a GitRepo", func() {
		It("prints an error", func() {
			gitRepo := &fleet.GitRepo{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gitrepo-without-bundles",
					Namespace: namespace,
				},
				Spec: fleet.GitRepoSpec{
					Repo: "https://example.com/fleet-examples.git",
				},
			}
			Expect(k8sClient.Create(ctx, gitRepo)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, gitRepo)
			})

			_, _, err := act([]string{"--type", "gitrepo", "--namespace", namespace, gitRepo.Name})
			Expect(err).NotTo(HaveOccurred())
		})
	})

	When("no bundles can be found for a HelmOp", func() {
		It("prints an error", func() {
			helmOp := &fleet.HelmOp{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "helmop-without-bundles",
					Namespace: namespace,
				},
			}
			Expect(k8sClient.Create(ctx, helmOp)).To(Succeed())
			DeferCleanup(func() {
				_ = k8sClient.Delete(ctx, helmOp)
			})

			_, _, err := act([]string{"--type", "helmop", "--namespace", namespace, helmOp.Name})
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
