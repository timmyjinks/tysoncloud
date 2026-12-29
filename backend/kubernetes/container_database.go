package kubernetes

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	resourcev1 "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1apply "k8s.io/client-go/applyconfigurations/apps/v1"
	appcorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	appmetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
)

const (
	RedisPort   int32 = 6379
	MongoDBPort int32 = 27017

	databaseLabel           = "tysoncloud.dev/database"
	databaseUserID    int64 = 999
	defaultDatabaseGB int32 = 5
)

type containerDatabase struct {
	image       string
	port        int32
	dataDir     string
	username    string
	database    string
	usernameEnv string
	passwordEnv string
	args        []string
	uri         url.URL
	formatLog   func(string) string
}

var containerDatabases = map[string]containerDatabase{
	"redis": {
		image:       "redis:8.2",
		port:        RedisPort,
		dataDir:     "/data",
		username:    "default",
		passwordEnv: "REDIS_PASSWORD",
		args:        []string{"--requirepass", "$(REDIS_PASSWORD)", "--appendonly", "yes", "--maxmemory", "768mb"},
		uri:         url.URL{Scheme: "redis"},
		formatLog:   func(line string) string { return line },
	},
	"mongodb": {
		image:       "mongo:8.0",
		port:        MongoDBPort,
		dataDir:     "/data/db",
		username:    "app",
		database:    "app",
		usernameEnv: "MONGO_INITDB_ROOT_USERNAME",
		passwordEnv: "MONGO_INITDB_ROOT_PASSWORD",
		args:        []string{"--wiredTigerCacheSizeGB", "0.25"},
		uri:         url.URL{Scheme: "mongodb", Path: "/app", RawQuery: "authSource=admin"},
		formatLog:   formatMongoDBLine,
	},
}

func containerDatabaseFor(engine string) (containerDatabase, error) {
	db, ok := containerDatabases[engine]
	if !ok {
		return containerDatabase{}, fmt.Errorf("unsupported container database engine %q", engine)
	}
	return db, nil
}

func databaseSecretName(name string) string  { return name + "-app" }
func databaseServiceName(name string) string { return name + "-rw" }

func databaseLabels(name string) map[string]string {
	return map[string]string{databaseLabel: name}
}

func (db containerDatabase) credentials(resource Resource, password string) map[string][]byte {
	host := databaseServiceName(resource.Name) + "." + resource.Namespace + ".svc.cluster.local"
	uri := db.uri
	uri.User = url.UserPassword(db.username, password)
	uri.Host = fmt.Sprintf("%s:%d", host, db.port)

	credentials := map[string][]byte{
		"username": []byte(db.username),
		"password": []byte(password),
		"host":     []byte(host),
		"port":     []byte(strconv.Itoa(int(db.port))),
		"uri":      []byte(uri.String()),
	}
	if db.database != "" {
		credentials["dbname"] = []byte(db.database)
	}
	return credentials
}

func (d *KubernetesService) CreateContainerDatabase(ctx context.Context, resource Resource) error {
	db, err := containerDatabaseFor(resource.Engine)
	if err != nil {
		return err
	}
	if err := d.ensureDatabaseSecret(ctx, resource, db); err != nil {
		return err
	}
	if err := d.ensureDatabaseVolume(ctx, resource); err != nil {
		return err
	}
	if err := d.applyDatabaseService(ctx, resource, db); err != nil {
		return err
	}
	return d.applyDatabaseDeployment(ctx, resource, db)
}

func (d *KubernetesService) ensureDatabaseSecret(ctx context.Context, resource Resource, db containerDatabase) error {
	secret := Resource{Namespace: resource.Namespace, Name: databaseSecretName(resource.Name)}
	existing, err := d.GetSecret(ctx, secret)
	if err != nil {
		return err
	}
	if existing["password"] != "" {
		return nil
	}
	secret.Env = db.credentials(resource, rand.Text())
	return d.CreateSecret(ctx, secret)
}

func (d *KubernetesService) ensureDatabaseVolume(ctx context.Context, resource Resource) error {
	_, err := d.clientset.CoreV1().PersistentVolumeClaims(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		return err
	}
	if resource.StorageGB <= 0 {
		resource.StorageGB = defaultDatabaseGB
	}
	return d.CreatePVC(ctx, resource)
}

func (d *KubernetesService) applyDatabaseService(ctx context.Context, resource Resource, db containerDatabase) error {
	service := appcorev1.Service(databaseServiceName(resource.Name), resource.Namespace).
		WithLabels(databaseLabels(resource.Name)).
		WithSpec(appcorev1.ServiceSpec().
			WithSelector(databaseLabels(resource.Name)).
			WithPorts(appcorev1.ServicePort().
				WithName(resource.Engine).
				WithProtocol(corev1.ProtocolTCP).
				WithPort(db.port).
				WithTargetPort(intstr.FromInt32(db.port))))

	_, err := d.clientset.CoreV1().Services(resource.Namespace).Apply(ctx, service, metav1.ApplyOptions{FieldManager: "tysoncloud"})
	return err
}

func (d *KubernetesService) applyDatabaseDeployment(ctx context.Context, resource Resource, db containerDatabase) error {
	fromSecret := func(name, key string) *appcorev1.EnvVarApplyConfiguration {
		return appcorev1.EnvVar().WithName(name).WithValueFrom(appcorev1.EnvVarSource().
			WithSecretKeyRef(appcorev1.SecretKeySelector().WithName(databaseSecretName(resource.Name)).WithKey(key)))
	}
	env := []*appcorev1.EnvVarApplyConfiguration{fromSecret(db.passwordEnv, "password")}
	if db.usernameEnv != "" {
		env = append(env, fromSecret(db.usernameEnv, "username"))
	}

	container := appcorev1.Container().
		WithName(resource.Engine).
		WithImage(db.image).
		WithImagePullPolicy(corev1.PullIfNotPresent).
		WithArgs(db.args...).
		WithEnv(env...).
		WithPorts(appcorev1.ContainerPort().WithName(resource.Engine).WithProtocol(corev1.ProtocolTCP).WithContainerPort(db.port)).
		WithVolumeMounts(appcorev1.VolumeMount().WithName("data").WithMountPath(db.dataDir)).
		WithReadinessProbe(appcorev1.Probe().
			WithTCPSocket(appcorev1.TCPSocketAction().WithPort(intstr.FromInt32(db.port))).
			WithPeriodSeconds(5).
			WithTimeoutSeconds(2).
			WithFailureThreshold(3)).
		WithResources(appcorev1.ResourceRequirements().
			WithLimits(corev1.ResourceList{
				corev1.ResourceCPU:    resourcev1.MustParse("500m"),
				corev1.ResourceMemory: resourcev1.MustParse("1Gi"),
			}).
			WithRequests(corev1.ResourceList{
				corev1.ResourceCPU:    resourcev1.MustParse("100m"),
				corev1.ResourceMemory: resourcev1.MustParse("128Mi"),
			})).
		WithSecurityContext(appcorev1.SecurityContext().
			WithAllowPrivilegeEscalation(false).
			WithPrivileged(false).
			WithCapabilities(appcorev1.Capabilities().WithDrop("ALL")).
			WithSeccompProfile(appcorev1.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault)))

	pod := appcorev1.PodSpec().
		WithContainers(container).
		WithVolumes(appcorev1.Volume().WithName("data").
			WithPersistentVolumeClaim(appcorev1.PersistentVolumeClaimVolumeSource().WithClaimName(resource.Name))).
		WithAutomountServiceAccountToken(false).
		WithEnableServiceLinks(false).
		WithHostUsers(false).
		WithSecurityContext(appcorev1.PodSecurityContext().
			WithRunAsNonRoot(true).
			WithRunAsUser(databaseUserID).
			WithRunAsGroup(databaseUserID).
			WithFSGroup(databaseUserID))

	deployment := appsv1apply.Deployment(resource.Name, resource.Namespace).
		WithLabels(databaseLabels(resource.Name)).
		WithSpec(appsv1apply.DeploymentSpec().
			WithReplicas(1).
			WithStrategy(appsv1apply.DeploymentStrategy().WithType(appsv1.RecreateDeploymentStrategyType)).
			WithSelector(appmetav1.LabelSelector().WithMatchLabels(databaseLabels(resource.Name))).
			WithTemplate(appcorev1.PodTemplateSpec().
				WithLabels(databaseLabels(resource.Name)).
				WithSpec(pod)))

	_, err := d.clientset.AppsV1().Deployments(resource.Namespace).Apply(ctx, deployment, metav1.ApplyOptions{FieldManager: "tysoncloud"})
	return err
}

func (d *KubernetesService) DeleteContainerDatabase(ctx context.Context, resource Resource) error {
	service := Resource{Namespace: resource.Namespace, Name: databaseServiceName(resource.Name)}
	secret := Resource{Namespace: resource.Namespace, Name: databaseSecretName(resource.Name)}
	for _, remove := range []func() error{
		func() error { return d.DeleteDeployment(ctx, resource) },
		func() error { return d.DeleteService(ctx, service) },
		func() error { return d.DeletePVC(ctx, resource) },
		func() error { return d.DeleteSecret(ctx, secret) },
	} {
		if err := remove(); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func deploymentStatus(deployment *appsv1.Deployment) DatabaseStatus {
	if deployment.Status.ReadyReplicas > 0 {
		return DatabaseStatus{Status: DatabaseRunning}
	}
	for _, c := range deployment.Status.Conditions {
		replicaFailure := c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue
		stalled := c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse
		if replicaFailure || stalled {
			return DatabaseStatus{DatabaseFailed, c.Message}
		}
	}
	return DatabaseStatus{DatabasePending, "Waiting for the database to start"}
}

func (d *KubernetesService) GetContainerDatabaseStatus(ctx context.Context, resource Resource) (DatabaseStatus, error) {
	deployment, err := d.clientset.AppsV1().Deployments(resource.Namespace).Get(ctx, resource.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return MissingDatabaseStatus, nil
	}
	if err != nil {
		return DatabaseStatus{}, err
	}
	return deploymentStatus(deployment), nil
}

func (d *KubernetesService) ListContainerDatabaseStatuses(ctx context.Context, namespace string) (map[string]DatabaseStatus, error) {
	list, err := d.clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{LabelSelector: databaseLabel})
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]DatabaseStatus, len(list.Items))
	for i := range list.Items {
		statuses[list.Items[i].Name] = deploymentStatus(&list.Items[i])
	}
	return statuses, nil
}

func (d *KubernetesService) GetContainerDatabaseLogs(ctx context.Context, resource Resource, lines chan string) error {
	db, err := containerDatabaseFor(resource.Engine)
	if err != nil {
		return err
	}
	return d.streamDatabaseLogs(ctx, resource, lines, databaseLogSource{
		selector:  databaseLabel + "=" + resource.Name,
		container: resource.Engine,
		format:    db.formatLog,
		problem: func(ctx context.Context) (string, error) {
			status, err := d.GetContainerDatabaseStatus(ctx, resource)
			if err != nil || status.Status == DatabaseRunning {
				return "", err
			}
			return status.Reason, nil
		},
	})
}
