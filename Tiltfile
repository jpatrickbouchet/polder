# Updates Polder in the kind cluster each time its code changes. A developer starts it
# from the root of the repository, after kind-cluster/create.sh created the cluster:
#
#   tilt up
#
# Tilt runs where the developer works, with the developer's kubeconfig and Docker. It
# stops with Ctrl-C. To go back to the images of kind-cluster/create.sh, run that script
# again.

cluster_context = 'kind-polder'

# Security: refuses any cluster but Polder's kind cluster. Tilt replaces the Deployment of
# polder-server with one that runs a development image, which holds a shell.
allow_k8s_contexts(cluster_context)
if k8s_context() != cluster_context:
    fail('Tilt runs on the cluster %s only. The current context is %s.' % (
        cluster_context,
        k8s_context(),
    ))

# Sends no usage data to Tilt's makers.
analytics_settings(enable = False)

# The folder that holds the compiled program, and the folder of the container that Tilt
# copies it to.
compiled_folder = '.tilt-build'
container_folder = '/tilt'

# Compiles polder-server for Linux, outside Docker. Go then keeps its build cache, so a
# change compiles in about a second.
local_resource(
    'polder-server-compile',
    'CGO_ENABLED=0 GOOS=linux go build -trimpath -o %s/polder-server ./cmd/polder-server' %
    compiled_folder,
    deps = ['cmd/polder-server', 'internal', 'go.mod', 'go.sum'],
)

# Builds the development image when Tilt starts. After a change, Tilt copies the new
# program into the running container and changes the file that restarts it. Tilt builds
# no new image and Kubernetes starts no new pod.
docker_build(
    'polder-server',
    '.',
    dockerfile = 'cmd/polder-server/Dockerfile.tilt',
    only = [compiled_folder + '/polder-server'],
    live_update = [
        sync(compiled_folder + '/polder-server', container_folder + '/polder-server'),
        run('date > %s/restart' % container_folder),
    ],
)

# Takes the Deployment of polder-server from the manifest of the cluster, and no other
# object of it. So "tilt down" deletes the Deployment only, and not the namespace that
# also holds the registry.
def polder_server_deployment():
    for cluster_object in decode_yaml_stream(read_file('kind-cluster/polder-server.yaml')):
        if cluster_object['kind'] == 'Deployment':
            return cluster_object
    fail('kind-cluster/polder-server.yaml holds no Deployment.')

# Gives the container one folder that it can write to, where Tilt copies the new program.
# The other files of the container stay read-only, as in the published manifest.
deployment = polder_server_deployment()
pod_spec = deployment['spec']['template']['spec']
pod_spec['volumes'] = [{'name': 'tilt', 'emptyDir': {}}]
pod_spec['containers'][0]['volumeMounts'] = [{'name': 'tilt', 'mountPath': container_folder}]
k8s_yaml(encode_yaml(deployment))
k8s_resource('polder-server', resource_deps = ['polder-server-compile'])

# Builds the image of the egress proxy and puts it in the kind node, as
# kind-cluster/create.sh does. An app that is already published keeps its egress proxy.
local_resource(
    'polder-egress-proxy-image',
    'docker build --quiet --file cmd/polder-egress-proxy/Dockerfile ' +
    '--tag polder-egress-proxy:dev . && ' +
    'kind load docker-image polder-egress-proxy:dev --name polder',
    deps = ['cmd/polder-egress-proxy', 'internal/egressproxy', 'go.mod', 'go.sum'],
)
