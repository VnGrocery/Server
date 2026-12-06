package mongo

import (
	"context"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// EnsureIndexes creates idempotent lookup and queue indexes so discovery,
// recommendations, audit verification, and background workers do not scan
// entire collections. Each index is applied individually so one legacy conflict
// never blocks the remaining indexes.
func EnsureIndexes(ctx context.Context, db *mongo.Database) {
	if db == nil {
		return
	}
	indexCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	specs := map[string][]mongo.IndexModel{
		authUsersCollection: {
			{Keys: bson.D{{Key: "emailLower", Value: 1}}},
			{Keys: bson.D{{Key: "googleSub", Value: 1}}},
		},
		refreshTokensCollection: {
			{Keys: bson.D{{Key: "tokenHash", Value: 1}}},
			{Keys: bson.D{{Key: "userId", Value: 1}, {Key: "status", Value: 1}}},
		},
		passwordResetTokensCollection: {
			{Keys: bson.D{{Key: "tokenHash", Value: 1}}},
		},
		bundleTokenUsesCollection: {
			{Keys: bson.D{{Key: "expiresAt", Value: 1}}},
		},
		shopsCollection: {
			{Keys: bson.D{{Key: "status", Value: 1}}},
			{Keys: bson.D{{Key: "ownerUserId", Value: 1}}},
			{Keys: bson.D{{Key: "chainAnchorStatus", Value: 1}}},
		},
		productsCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "status", Value: 1}}},
			{Keys: bson.D{{Key: "ownerUserId", Value: 1}}},
			{Keys: bson.D{{Key: "status", Value: 1}, {Key: "category", Value: 1}}},
		},
		pledgesCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "createdAt", Value: -1}}},
			{
				Keys: bson.D{{Key: "bundleId", Value: 1}},
				Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{
					"bundleId": bson.M{"$type": "string", "$gt": ""},
				}),
			},
			{Keys: bson.D{{Key: "chainAnchorStatus", Value: 1}}},
		},
		buyerChecksCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "buyerUserId", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "productId", Value: 1}, {Key: "buyerUserId", Value: 1}}},
		},
		shopReviewsCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "status", Value: 1}}},
			{Keys: bson.D{{Key: "reviewerUserId", Value: 1}}},
		},
		productCommentsCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "productId", Value: 1}, {Key: "createdAt", Value: -1}}},
		},
		productFreshnessReportsCollection: {
			{Keys: bson.D{{Key: "productId", Value: 1}, {Key: "status", Value: 1}}},
			{Keys: bson.D{{Key: "reporterUserId", Value: 1}, {Key: "createdAt", Value: -1}}},
			{Keys: bson.D{{Key: "reviewStatus", Value: 1}}},
			{Keys: bson.D{{Key: "chainAnchorStatus", Value: 1}}},
		},
		vouchersCollection: {
			{Keys: bson.D{{Key: "shopId", Value: 1}, {Key: "active", Value: 1}}},
			{Keys: bson.D{{Key: "code", Value: 1}}},
			{Keys: bson.D{{Key: "active", Value: 1}, {Key: "manual", Value: 1}}},
		},
		userVouchersCollection: {
			{Keys: bson.D{{Key: "userId", Value: 1}, {Key: "voucherId", Value: 1}}},
			{Keys: bson.D{{Key: "used", Value: 1}}},
		},
		eventLogsCollection: {
			{Keys: bson.D{{Key: "resourceType", Value: 1}, {Key: "resourceId", Value: 1}, {Key: "sequence", Value: -1}}},
			{Keys: bson.D{{Key: "actorUserId", Value: 1}, {Key: "createdAt", Value: -1}}},
		},
		engagementsCollection: {
			{Keys: bson.D{{Key: "targetType", Value: 1}, {Key: "targetId", Value: 1}, {Key: "kind", Value: 1}}},
			{Keys: bson.D{{Key: "userId", Value: 1}, {Key: "targetType", Value: 1}, {Key: "targetId", Value: 1}}},
		},
		notificationsCollection: {
			{Keys: bson.D{{Key: "userId", Value: 1}, {Key: "createdAt", Value: -1}}},
		},
	}

	for collectionName, models := range specs {
		for _, model := range models {
			if _, err := db.Collection(collectionName).Indexes().CreateOne(indexCtx, model); err != nil {
				log.Printf("[warn] failed to ensure index on %s: %v", collectionName, err)
			}
		}
	}
}
