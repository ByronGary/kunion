package finops

import (
	"regexp"
	"slices"
	"strings"
)

// CategoryVersion changes whenever the table below does: daily rows store
// the category given when they were read, and the Collector re-reads the
// daily window when the version it stored is older.
const CategoryVersion = 1

// Category keys, in the order reports list them.
const (
	CatCompute    = "compute"
	CatDatabase   = "database"
	CatStorage    = "storage"
	CatNetworking = "networking"
	CatContainers = "containers"
	CatAI         = "ai"
	CatAnalytics  = "analytics"
	CatManagement = "management"
	CatOther      = "other"
	// CatTax is the provider's tax: its own line, never a category's.
	CatTax = "tax"
)

// Category is one group of services in the reports.
type Category struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Services are the provider's service names that belong here.
	Services []string `json:"services"`
	// Contains matches service names that hold one of these strings (for
	// families of services, such as the models sold through Amazon Bedrock).
	Contains []string `json:"contains,omitempty"`
}

// UsageRule moves the usage types of a mixed service to a category: the
// usage type, without its region prefix ("USE1-"), starts with or contains
// one of Match.
type UsageRule struct {
	Service  string   `json:"service"`
	Match    []string `json:"match"`
	Category string   `json:"category"`
	// Note says what the rule is for, in the UI's category table.
	Note string `json:"note"`
}

// Services named in more than one place.
const (
	ServiceEC2Compute = "Amazon Elastic Compute Cloud - Compute"
	ServiceEC2Other   = "EC2 - Other"
	ServiceTax        = "Tax"
)

// Categories is the category table, in report order. Tax is last and is
// shown as its own line.
var Categories = []Category{
	{Key: CatCompute, Label: "Compute", Services: []string{
		ServiceEC2Compute, "AWS Lambda", "Amazon Lightsail", "AWS App Runner", "AWS Batch",
		"AWS Elastic Beanstalk", "AWS Outposts", "Amazon EC2 Image Builder",
	}},
	{Key: CatDatabase, Label: "Database", Services: []string{
		"Amazon Relational Database Service", "Amazon DynamoDB", "Amazon ElastiCache", "Amazon Redshift",
		"Amazon DocumentDB (with MongoDB compatibility)", "Amazon Neptune", "Amazon MemoryDB",
		"Amazon Keyspaces (for Apache Cassandra)", "Amazon Timestream", "Amazon Aurora DSQL", "AWS Database Migration Service",
	}},
	{Key: CatStorage, Label: "Storage", Services: []string{
		"Amazon Simple Storage Service", "Amazon Elastic File System", "Amazon FSx", "AWS Backup", "Amazon Glacier",
		"Amazon S3 Glacier Deep Archive", "AWS Storage Gateway", "Amazon Elastic Block Store", "AWS Elastic Disaster Recovery",
	}},
	{Key: CatNetworking, Label: "Networking", Services: []string{
		"Amazon Virtual Private Cloud", "Amazon CloudFront", "Amazon Route 53", "Elastic Load Balancing", "AWS Data Transfer",
		"Amazon API Gateway", "AWS Direct Connect", "AWS Global Accelerator", "AWS Network Firewall", "AWS Transit Gateway",
		"AWS Cloud Map", "AWS Verified Access",
	}},
	{Key: CatContainers, Label: "Containers", Services: []string{
		"Amazon Elastic Container Service for Kubernetes", "Amazon Elastic Container Service",
		"Amazon EC2 Container Registry (ECR)", "Amazon EC2 Container Service",
	}},
	{Key: CatAI, Label: "AI and ML", Services: []string{
		"Amazon Bedrock", "Amazon SageMaker", "Amazon Rekognition", "Amazon Comprehend", "Amazon Textract", "Amazon Transcribe",
		"Amazon Translate", "Amazon Polly", "Amazon Kendra", "Amazon Q", "Amazon Lex", "Amazon Personalize", "Amazon Bedrock AgentCore",
	}, Contains: []string{"(Amazon Bedrock Edition)"}},
	{Key: CatAnalytics, Label: "Analytics", Services: []string{
		"Amazon Athena", "AWS Glue", "Amazon Kinesis", "Amazon Kinesis Firehose", "Amazon Data Firehose", "Amazon Elastic MapReduce",
		"Amazon EMR", "Amazon QuickSight", "Amazon Managed Streaming for Apache Kafka", "Amazon OpenSearch Service",
		"AWS Lake Formation", "Amazon Kinesis Analytics", "Amazon Managed Service for Apache Flink",
	}},
	{Key: CatManagement, Label: "Management and security", Services: []string{
		"AmazonCloudWatch", "AWS CloudTrail", "AWS Config", "AWS Key Management Service", "AWS Secrets Manager", "Amazon GuardDuty",
		"AWS Security Hub", "AWS WAF", "AWS Shield", "Amazon Inspector", "AWS Systems Manager", "AWS Cost Explorer", "AWS CloudShell",
		"AWS Certificate Manager", "Amazon Cognito", "Amazon Macie", "AWS X-Ray", "Amazon Managed Service for Prometheus",
		"Amazon Managed Grafana", "AWS Identity and Access Management Access Analyzer", "AWS Budgets", "AWS CloudFormation",
		"AWS Directory Service", "AWS Support (Basic)", "AWS Support (Developer)", "AWS Support (Business)", "AWS Support (Enterprise)",
		"Amazon Detective", "AWS Firewall Manager",
	}},
	{Key: CatOther, Label: "Other"},
	{Key: CatTax, Label: "Tax", Services: []string{ServiceTax}},
}

// UsageRules split mixed services by usage type. EC2 - Other holds what an
// instance uses besides its own hours: volumes and snapshots (storage), NAT
// gateways, data transfer, Elastic IPs and public IPv4 addresses
// (networking).
var UsageRules = []UsageRule{
	{Service: ServiceEC2Other, Match: []string{"EBS:", "EBSOptimized", "TimedStorage", "SnapshotUsage", "FastSnapshotRestore"}, Category: CatStorage,
		Note: "EBS volumes, snapshots and their I/O"},
	{Service: ServiceEC2Other, Match: []string{"NatGateway", "DataTransfer", "Out-Bytes", "In-Bytes", "ElasticIP:", "PublicIPv4", "VpcEndpoint",
		"TransitGateway", "LoadBalancer", "LCUUsage", "VPN"}, Category: CatNetworking,
		Note: "NAT gateways, data transfer, Elastic IPs, public IPv4, endpoints"},
	{Service: ServiceEC2Other, Match: []string{"CPUCredits", "Dedicated", "HostUsage", "BoxUsage", "SpotUsage"}, Category: CatCompute,
		Note: "instance-related charges: CPU credits, dedicated hosts"},
}

// regionPrefix is the region code Cost Explorer puts before most usage
// types ("USE1-", "EUC1-", "APS2-", the older "EU-"), at most twice
// ("USE1-USW2-…", "USE1-LAX1-…"). Region codes carry a digit, so "AWS-" and
// "VPN-" stay.
var regionPrefix = regexp.MustCompile(`^(?:[A-Z]{2,3}[0-9]-|EU-){1,2}`)

var (
	byService  = map[string]string{}
	categoryIx = map[string]int{}
)

func init() {
	for i, c := range Categories {
		categoryIx[c.Key] = i
		for _, s := range c.Services {
			byService[s] = c.Key
		}
	}
}

// CategoryOf returns the category of a service's usage type (usage may be
// empty: the service's own category).
func CategoryOf(service, usage string) string {
	if usage != "" {
		u := regionPrefix.ReplaceAllString(usage, "")
		for _, r := range UsageRules {
			if r.Service != service {
				continue
			}
			for _, m := range r.Match {
				if strings.HasPrefix(u, m) || strings.Contains(u, m) {
					return r.Category
				}
			}
		}
	}
	if c, ok := byService[service]; ok {
		return c
	}
	if service == ServiceEC2Other {
		return CatCompute // a usage type no rule names
	}
	for _, c := range Categories {
		for _, s := range c.Contains {
			if strings.Contains(service, s) {
				return c.Key
			}
		}
	}
	return CatOther
}

// CategoryLabel is a category's label ("Other" for an unknown key).
func CategoryLabel(key string) string {
	if i, ok := categoryIx[key]; ok {
		return Categories[i].Label
	}
	return "Other"
}

// categoryOrder sorts category keys in table order.
func categoryOrder(a, b string) int {
	ia, oka := categoryIx[a]
	ib, okb := categoryIx[b]
	if !oka {
		ia = len(Categories)
	}
	if !okb {
		ib = len(Categories)
	}
	if ia != ib {
		return ia - ib
	}
	return strings.Compare(a, b)
}

// CategoryKeys lists the category keys in report order.
func CategoryKeys() []string {
	out := make([]string, 0, len(Categories))
	for _, c := range Categories {
		out = append(out, c.Key)
	}
	return out
}

// knownService reports whether the table names service (exactly or by a
// Contains rule).
func knownService(service string) bool {
	if _, ok := byService[service]; ok || service == ServiceEC2Other {
		return true
	}
	return slices.ContainsFunc(Categories, func(c Category) bool {
		return slices.ContainsFunc(c.Contains, func(s string) bool { return strings.Contains(service, s) })
	})
}
